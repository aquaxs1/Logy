//go:build windows

package apps

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const isWindows = true

var (
	user32                    = windows.NewLazySystemDLL("user32.dll")
	gdi32                     = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procGetWindowTextLengthW  = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW        = user32.NewProc("GetWindowTextW")
	procGetWindow             = user32.NewProc("GetWindow")
	procGetWindowLongPtrW     = user32.NewProc("GetWindowLongPtrW")
	procPrivateExtractIconsW  = user32.NewProc("PrivateExtractIconsW")
	procGetIconInfo           = user32.NewProc("GetIconInfo")
	procDestroyIcon           = user32.NewProc("DestroyIcon")
	procGetDC                 = user32.NewProc("GetDC")
	procReleaseDC             = user32.NewProc("ReleaseDC")
	procGetObjectW            = gdi32.NewProc("GetObjectW")
	procGetDIBits             = gdi32.NewProc("GetDIBits")
	procDeleteObject          = gdi32.NewProc("DeleteObject")
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
)

var ignoredExe = map[string]bool{
	"explorer": true, "applicationframehost": true, "textinputhost": true, "systemsettings": true,
	"searchhost": true, "searchapp": true, "startmenuexperiencehost": true, "shellexperiencehost": true,
	"lockapp": true, "logy": true, "msedgewebview2": true, "shellhost": true, "widgets": true,
	"nvidia-overlay": true, "gamebar": true, "gamebarftserver": true, "peopleexperiencehost": true,
}

type win struct {
	pid   uint32
	title string
}

var (
	enumMu   sync.Mutex
	enumWins []win
	// Created once: Windows limits the number of callbacks per process.
	enumCallback = syscall.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		if !windows.IsWindowVisible(hwnd) {
			return 1
		}
		if owner, _, _ := procGetWindow.Call(uintptr(hwnd), 4 /*GW_OWNER*/); owner != 0 {
			return 1
		}
		const gwlExStyle = ^uintptr(19) // -20
		ex, _, _ := procGetWindowLongPtrW.Call(uintptr(hwnd), gwlExStyle)
		if ex&0x80 != 0 { // WS_EX_TOOLWINDOW
			return 1
		}
		var cloaked uint32
		if procDwmGetWindowAttribute.Find() == nil {
			procDwmGetWindowAttribute.Call(uintptr(hwnd), 14 /*DWMWA_CLOAKED*/, uintptr(unsafe.Pointer(&cloaked)), 4)
		}
		if cloaked != 0 {
			return 1
		}
		n, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
		if n == 0 {
			return 1
		}
		buf := make([]uint16, n+1)
		procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), n+1)
		var pid uint32
		windows.GetWindowThreadProcessId(hwnd, &pid)
		enumWins = append(enumWins, win{pid, windows.UTF16ToString(buf)})
		return 1
	})
)

// Running lists applications that currently have a visible top-level window.
func Running() []Proc {
	enumMu.Lock()
	enumWins = enumWins[:0]
	windows.EnumWindows(enumCallback, nil)
	wins := append([]win(nil), enumWins...)
	enumMu.Unlock()

	self := uint32(os.Getpid())
	byExe := map[string]*Proc{}
	var order []string
	for _, w := range wins {
		if w.pid == self || w.pid == 0 {
			continue
		}
		exe := processPath(w.pid)
		if exe == "" {
			continue
		}
		k := Key(exe)
		if ignoredExe[k] {
			continue
		}
		if p, ok := byExe[strings.ToLower(exe)]; ok {
			if p.Title == "" {
				p.Title = w.title
			}
			continue
		}
		name, company := versionInfo(exe)
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
		}
		p := &Proc{PID: int(w.pid), Exe: exe, Name: name, Title: w.title, Company: company, IconSrc: exe}
		byExe[strings.ToLower(exe)] = p
		order = append(order, strings.ToLower(exe))
	}
	out := make([]Proc, 0, len(order))
	for _, k := range order {
		out = append(out, *byExe[k])
	}
	return out
}

func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

var (
	versionMu    sync.Mutex
	versionCache = map[string][2]string{}
)

// versionInfo reads FileDescription/ProductName and CompanyName of an exe.
func versionInfo(path string) (name, company string) {
	versionMu.Lock()
	defer versionMu.Unlock()
	if v, ok := versionCache[path]; ok {
		return v[0], v[1]
	}
	defer func() { versionCache[path] = [2]string{name, company} }()
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return "", ""
	}
	data := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&data[0])); err != nil {
		return "", ""
	}
	var trans *[2]uint16
	var tl uint32
	lang := "040904b0"
	if windows.VerQueryValue(unsafe.Pointer(&data[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&trans), &tl) == nil && tl >= 4 {
		lang = fmt.Sprintf("%04x%04x", trans[0], trans[1])
	}
	get := func(key string) string {
		var p *uint16
		var l uint32
		if windows.VerQueryValue(unsafe.Pointer(&data[0]), `\StringFileInfo\`+lang+`\`+key, unsafe.Pointer(&p), &l) != nil || l == 0 {
			return ""
		}
		return strings.TrimSpace(windows.UTF16PtrToString(p))
	}
	name = get("FileDescription")
	if name == "" || len(name) > 60 {
		if pn := get("ProductName"); pn != "" {
			name = pn
		}
	}
	return name, get("CompanyName")
}

// InstalledApps reads the uninstall registry keys.
func InstalledApps() []Installed {
	type root struct {
		k    registry.Key
		path string
	}
	roots := []root{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}
	seen := map[string]bool{}
	var out []Installed
	for _, r := range roots {
		k, err := registry.OpenKey(r.k, r.path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			sk, err := registry.OpenKey(r.k, r.path+`\`+n, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			str := func(v string) string { s, _, _ := sk.GetStringValue(v); return strings.TrimSpace(s) }
			num := func(v string) uint64 { x, _, _ := sk.GetIntegerValue(v); return x }
			a := Installed{Name: str("DisplayName"), Publisher: str("Publisher"), InstallDir: str("InstallLocation")}
			icon := str("DisplayIcon")
			parent := str("ParentKeyName")
			sys := num("SystemComponent")
			sk.Close()
			if a.Name == "" || parent != "" || sys == 1 || strings.HasPrefix(a.Name, "Update for") ||
				strings.Contains(a.Name, "(KB") || seen[strings.ToLower(a.Name)] {
				continue
			}
			seen[strings.ToLower(a.Name)] = true
			iconPath := strings.Trim(strings.SplitN(icon, ",", 2)[0], `"`)
			if strings.HasSuffix(strings.ToLower(iconPath), ".exe") {
				a.Exe = iconPath
				if a.InstallDir == "" {
					a.InstallDir = filepath.Dir(iconPath)
				}
			}
			a.IconSrc = icon
			a.ID = cleanID(a.Name)
			out = append(out, a)
		}
	}
	return out
}

func installedNames(a Installed) (names, companies, dirs []string) {
	names = []string{a.Name}
	if a.Exe != "" {
		names = append(names, strings.TrimSuffix(filepath.Base(a.Exe), filepath.Ext(a.Exe)))
	}
	if a.InstallDir != "" {
		names = append(names, filepath.Base(strings.TrimRight(a.InstallDir, `\/`)))
		dirs = append(dirs, a.InstallDir)
	}
	companies = []string{a.Publisher}
	return
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type bitmap struct {
	BmType       int32
	BmWidth      int32
	BmHeight     int32
	BmWidthBytes int32
	BmPlanes     uint16
	BmBitsPixel  uint16
	BmBits       uintptr
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

// Icon extracts an icon from an .exe/.dll/.ico ("path,index" is accepted)
// and returns it as PNG.
func Icon(src string) ([]byte, string, error) {
	src = strings.TrimSpace(src)
	idx := 0
	if i := strings.LastIndex(src, ","); i > 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(src[i+1:])); err == nil {
			idx, src = n, src[:i]
		}
	}
	src = os.ExpandEnv(strings.Trim(src, `"`))
	if src == "" {
		return nil, "", errors.New("kein Icon")
	}
	p, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return nil, "", err
	}
	var hicon uintptr
	var id uint32
	n, _, _ := procPrivateExtractIconsW.Call(uintptr(unsafe.Pointer(p)), uintptr(idx), 64, 64,
		uintptr(unsafe.Pointer(&hicon)), uintptr(unsafe.Pointer(&id)), 1, 0)
	if n == 0 || n == 0xFFFFFFFF || hicon == 0 {
		return nil, "", errors.New("kein Icon gefunden")
	}
	defer procDestroyIcon.Call(hicon)
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(hicon, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil, "", errors.New("GetIconInfo fehlgeschlagen")
	}
	defer procDeleteObject.Call(ii.HbmMask)
	if ii.HbmColor == 0 {
		return nil, "", errors.New("monochromes Icon")
	}
	defer procDeleteObject.Call(ii.HbmColor)
	var bm bitmap
	procGetObjectW.Call(ii.HbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	w, h := int(bm.BmWidth), int(bm.BmHeight)
	if w <= 0 || h <= 0 || w > 512 || h > 512 {
		return nil, "", errors.New("ungültige Icon-Größe")
	}
	color := dibits(ii.HbmColor, w, h)
	hasAlpha := false
	for i := 3; i < len(color); i += 4 {
		if color[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	if !hasAlpha {
		mask = dibits(ii.HbmMask, w, h)
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		b, g, r, a := color[4*i], color[4*i+1], color[4*i+2], color[4*i+3]
		if !hasAlpha {
			a = 255
			if mask != nil && mask[4*i] != 0 {
				a = 0
			}
		}
		img.Pix[4*i], img.Pix[4*i+1], img.Pix[4*i+2], img.Pix[4*i+3] = r, g, b, a
	}
	// Premultiplied -> straight alpha.
	if hasAlpha {
		for i := 0; i < len(img.Pix); i += 4 {
			if a := img.Pix[i+3]; a != 0 && a != 255 {
				for c := 0; c < 3; c++ {
					v := int(img.Pix[i+c]) * 255 / int(a)
					if v > 255 {
						v = 255
					}
					img.Pix[i+c] = uint8(v)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/png", nil
}

func dibits(hbm uintptr, w, h int) []byte {
	hdr := bitmapInfoHeader{BiSize: 40, BiWidth: int32(w), BiHeight: -int32(h), BiPlanes: 1, BiBitCount: 32}
	// BITMAPINFO = header + one RGBQUAD; reserve extra room.
	bi := make([]byte, 40+16)
	*(*bitmapInfoHeader)(unsafe.Pointer(&bi[0])) = hdr
	buf := make([]byte, w*h*4)
	dc, _, _ := procGetDC.Call(0)
	procGetDIBits.Call(dc, hbm, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi[0])), 0)
	procReleaseDC.Call(0, dc)
	return buf
}

// DisplayName returns a readable name for an executable (file description).
func DisplayName(exe string) string {
	if exe == "" {
		return ""
	}
	if n, _ := versionInfo(exe); n != "" {
		return n
	}
	return strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
}
