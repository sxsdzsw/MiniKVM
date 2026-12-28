//go:build windows

package dnd

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"minikvm/internal/clip"
	"minikvm/internal/proto"
)

const (
	sOK                        uintptr = 0x00000000
	sFalse                     uintptr = 0x00000001
	eNoInterface               uintptr = 0x80004002
	eNotImpl                   uintptr = 0x80004001
	dvEFormatEtc               uintptr = 0x80040064
	dragDropSDrop              uintptr = 0x00040100
	dragDropSCancel            uintptr = 0x00040101
	dragDropSUseDefaultCursors uintptr = 0x00040102

	dropEffectNone uint32 = 0
	dropEffectCopy uint32 = 1

	mkLButton uint32 = 0x0001

	cfDIBDnd         uint16 = 8
	cfUnicodeTextDnd uint16 = 13
	cfHDropDnd       uint16 = 15

	dvAspectContent uint32 = 1
	tymedHGlobal    uint32 = 1
	dataDirGet      uint32 = 1
	gmemMoveableDnd        = 0x0002

	wsPopupDnd         = 0x80000000
	wsExTopMostDnd     = 0x00000008
	wsExTransparentDnd = 0x00000020
	wsExToolWindowDnd  = 0x00000080
	wsExLayeredDnd     = 0x00080000
	wsExNoActivateDnd  = 0x08000000
	lwaAlphaDnd        = 0x00000002
	hwndTopMostDnd     = ^uintptr(0)
	swHideDnd          = 0
	swShowDnd          = 5
	swShowNADnd        = 8
	swpNoSizeDnd       = 0x0001
	swpNoZOrderDnd     = 0x0004
	swpNoActivateDnd   = 0x0010
	swpShowWindowDnd   = 0x0040
	maActivate         = 1
	maNoActivate       = 3

	wmPaintDnd      = 0x000F
	wmEraseBkgndDnd = 0x0014
	wmMouseActivate = 0x0021
	wmAppJob        = 0x8000 + 40
	wmAppQuitDnd    = 0x8000 + 41

	inputMouseDnd    uint32 = 0
	inputKeybdDnd    uint32 = 1
	mouseMoveDnd     uint32 = 0x0001
	mouseLeftDownDnd uint32 = 0x0002
	mouseLeftUpDnd   uint32 = 0x0004
	keyUpDnd         uint32 = 0x0002
	vkControlDnd     uint16 = 0x11
	vkEscapeDnd      uint16 = 0x1B
	vkVDnd           uint16 = 0x56

	miniKVMInjectedTagDnd uintptr = 0x4D4B564D

	ghostHeightDnd    int32 = 34
	ghostMinWidthDnd  int32 = 156
	ghostMaxWidthDnd  int32 = 340
	progressWidthDnd  int32 = 336
	progressHeightDnd int32 = 76
	spiGetWorkAreaDnd       = 0x0030

	transparentBkDnd = 1
	psSolidDnd       = 0
	fwMediumDnd      = 500
	fwSemiBoldDnd    = 600
	dtRightDnd       = 0x00000002
	dtVCenterDnd     = 0x00000004
	dtSingleLineDnd  = 0x00000020
	dtEndEllipsisDnd = 0x00008000
)

var (
	ole32Dnd    = syscall.NewLazyDLL("ole32.dll")
	user32Dnd   = syscall.NewLazyDLL("user32.dll")
	gdi32Dnd    = syscall.NewLazyDLL("gdi32.dll")
	kernel32Dnd = syscall.NewLazyDLL("kernel32.dll")
	shell32Dnd  = syscall.NewLazyDLL("shell32.dll")

	procOleInitialize          = ole32Dnd.NewProc("OleInitialize")
	procOleUninitialize        = ole32Dnd.NewProc("OleUninitialize")
	procRegisterDragDrop       = ole32Dnd.NewProc("RegisterDragDrop")
	procRevokeDragDrop         = ole32Dnd.NewProc("RevokeDragDrop")
	procDoDragDrop             = ole32Dnd.NewProc("DoDragDrop")
	procReleaseStgMedium       = ole32Dnd.NewProc("ReleaseStgMedium")
	procCoTaskMemFree          = ole32Dnd.NewProc("CoTaskMemFree")

	procRegisterClassExWDnd    = user32Dnd.NewProc("RegisterClassExW")
	procCreateWindowExWDnd     = user32Dnd.NewProc("CreateWindowExW")
	procDestroyWindowDnd       = user32Dnd.NewProc("DestroyWindow")
	procDefWindowProcWDnd      = user32Dnd.NewProc("DefWindowProcW")
	procGetMessageWDnd         = user32Dnd.NewProc("GetMessageW")
	procTranslateMessageDnd    = user32Dnd.NewProc("TranslateMessage")
	procDispatchMessageWDnd    = user32Dnd.NewProc("DispatchMessageW")
	procPostMessageWDnd        = user32Dnd.NewProc("PostMessageW")
	procPostQuitMessageDnd     = user32Dnd.NewProc("PostQuitMessage")
	procSetWindowPosDnd             = user32Dnd.NewProc("SetWindowPos")
	procGetForegroundWindowDnd      = user32Dnd.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessIdDnd = user32Dnd.NewProc("GetWindowThreadProcessId")
	procAttachThreadInputDnd        = user32Dnd.NewProc("AttachThreadInput")
	procSetForegroundWindowDnd      = user32Dnd.NewProc("SetForegroundWindow")
	procSetActiveWindowDnd          = user32Dnd.NewProc("SetActiveWindow")
	procBringWindowToTopDnd         = user32Dnd.NewProc("BringWindowToTop")
	procReleaseCaptureDnd           = user32Dnd.NewProc("ReleaseCapture")
	procGetGUIThreadInfoDnd         = user32Dnd.NewProc("GetGUIThreadInfo")
	procGetAsyncKeyStateDnd         = user32Dnd.NewProc("GetAsyncKeyState")
	procShowWindowDnd               = user32Dnd.NewProc("ShowWindow")
	procUpdateWindowDnd        = user32Dnd.NewProc("UpdateWindow")
	procInvalidateRectDnd      = user32Dnd.NewProc("InvalidateRect")
	procGetClientRectDnd       = user32Dnd.NewProc("GetClientRect")
	procBeginPaintDnd          = user32Dnd.NewProc("BeginPaint")
	procEndPaintDnd            = user32Dnd.NewProc("EndPaint")
	procDrawTextWDnd           = user32Dnd.NewProc("DrawTextW")
	procGetSystemMetricsDnd         = user32Dnd.NewProc("GetSystemMetrics")
	procSystemParametersInfoWDnd    = user32Dnd.NewProc("SystemParametersInfoW")
	procSetLayeredWinAttrDnd        = user32Dnd.NewProc("SetLayeredWindowAttributes")
	procSetCursorPosDnd        = user32Dnd.NewProc("SetCursorPos")
	procSendInputDnd           = user32Dnd.NewProc("SendInput")
	procRegisterClipFormatWDnd = user32Dnd.NewProc("RegisterClipboardFormatW")
	procSetThreadDpiAwareDnd   = user32Dnd.NewProc("SetThreadDpiAwarenessContext")

	procCreateSolidBrushDnd = gdi32Dnd.NewProc("CreateSolidBrush")
	procCreatePenDnd        = gdi32Dnd.NewProc("CreatePen")
	procSelectObjectDnd     = gdi32Dnd.NewProc("SelectObject")
	procDeleteObjectDnd     = gdi32Dnd.NewProc("DeleteObject")
	procRoundRectDnd        = gdi32Dnd.NewProc("RoundRect")
	procSetBkModeDnd        = gdi32Dnd.NewProc("SetBkMode")
	procSetTextColorDnd     = gdi32Dnd.NewProc("SetTextColor")
	procCreateFontWDnd      = gdi32Dnd.NewProc("CreateFontW")

	procGetCurrentThreadIdDnd  = kernel32Dnd.NewProc("GetCurrentThreadId")
	procGetModuleHandleWDnd    = kernel32Dnd.NewProc("GetModuleHandleW")
	procGlobalAllocDnd         = kernel32Dnd.NewProc("GlobalAlloc")
	procGlobalLockDnd          = kernel32Dnd.NewProc("GlobalLock")
	procGlobalUnlockDnd        = kernel32Dnd.NewProc("GlobalUnlock")
	procGlobalSizeDnd          = kernel32Dnd.NewProc("GlobalSize")

	procDragQueryFileWDnd      = shell32Dnd.NewProc("DragQueryFileW")
	procSHParseDisplayName     = shell32Dnd.NewProc("SHParseDisplayName")
	procILFindLastID           = shell32Dnd.NewProc("ILFindLastID")
	procSHCreateDataObject     = shell32Dnd.NewProc("SHCreateDataObject")
	procSHCreateStdEnumFmtEtc  = shell32Dnd.NewProc("SHCreateStdEnumFmtEtc")
)

// Windows x64 COM GUID (16 bytes).
type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIUnknown    = comGUID{0x00000000, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDropTarget = comGUID{0x00000122, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDropSource = comGUID{0x00000121, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIDataObject = comGUID{0x0000010E, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

// FORMATETC on Windows amd64 (exact 32-byte ABI layout).
type formatEtc struct {
	cfFormat uint16
	_        [6]byte
	ptd      uintptr
	dwAspect uint32
	lindex   int32
	tymed    uint32
	_        uint32
}

// STGMEDIUM on Windows amd64 (exact 24-byte ABI layout).
type stgMedium struct {
	tymed          uint32
	_              uint32
	data           uintptr
	pUnkForRelease uintptr
}

type dndWndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type dndMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
}

type dndPoint struct {
	X int32
	Y int32
}

type dndRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// PAINTSTRUCT on Windows amd64 (exact 72-byte ABI layout).
type dndPaintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     dndRect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
	_           [4]byte
}

// GUITHREADINFO on Windows amd64 (exact 72-byte ABI layout).
type dndGUIThreadInfo struct {
	CbSize        uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       dndRect
}

// Win64 INPUT (MOUSEINPUT): Type(4)+pad(4)+Mi(32) = 40 bytes exact.
type dndMouseInput struct {
	Type uint32
	_    uint32
	Mi   struct {
		Dx          int32
		Dy          int32
		MouseData   uint32
		DwFlags     uint32
		Time        uint32
		DwExtraInfo uintptr
	}
}

// Win64 INPUT (KEYBDINPUT): Type(4)+pad(4)+Ki(24)+pad(8) = 40 bytes exact.
type dndKeybdInput struct {
	Type uint32
	_    uint32
	Ki   struct {
		WVk         uint16
		WScan       uint16
		DwFlags     uint32
		Time        uint32
		DwExtraInfo uintptr
	}
	_ [8]byte
}

// 编译期锁死 Win64 SendInput INPUT 结构体严格等于 40 字节（否则 SendInput 直接返回 ERROR_INVALID_PARAMETER）。
var (
	_ [40]byte = [unsafe.Sizeof(dndMouseInput{})]byte{}
	_ [40]byte = [unsafe.Sizeof(dndKeybdInput{})]byte{}
)

// ───────────── COM Singleton VTables (pinned at package level, never moved by Go GC) ─────────────

type dropTargetVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	DragEnter      uintptr
	DragOver       uintptr
	DragLeave      uintptr
	Drop           uintptr
}

type comDropTarget struct {
	vtbl *dropTargetVtbl
	ref  int32
}

type dropSourceVtbl struct {
	QueryInterface    uintptr
	AddRef            uintptr
	Release           uintptr
	QueryContinueDrag uintptr
	GiveFeedback      uintptr
}

type comDropSource struct {
	vtbl *dropSourceVtbl
	ref  int32
}

type dataObjectVtbl struct {
	QueryInterface        uintptr
	AddRef                uintptr
	Release               uintptr
	GetData               uintptr
	GetDataHere           uintptr
	QueryGetData          uintptr
	GetCanonicalFormatEtc uintptr
	SetData               uintptr
	EnumFormatEtc         uintptr
	DAdvise               uintptr
	DUnadvise             uintptr
	EnumDAdvise           uintptr
}

type comStaticDataObject struct {
	vtbl *dataObjectVtbl
	ref  int32
}

type staticFormatEntry struct {
	format uint16
	data   []byte
}

var (
	comInitOnce sync.Once
	gDropTarget comDropTarget
	gDropSource comDropSource
	gDataObject comStaticDataObject
	gTargetVtbl dropTargetVtbl
	gSourceVtbl dropSourceVtbl
	gDataVtbl   dataObjectVtbl

	gDataMu       sync.RWMutex
	gStaticFmts   []staticFormatEntry
	gPngFormatID  uint16

	winBeMu sync.Mutex
	winBe   *windowsBackend
)

func getPNGClipFormat() uint16 {
	if gPngFormatID == 0 {
		name, _ := syscall.UTF16PtrFromString("PNG")
		id, _, _ := procRegisterClipFormatWDnd.Call(uintptr(unsafe.Pointer(name)))
		gPngFormatID = uint16(id)
	}
	return gPngFormatID
}

func initCOMSingletons() {
	comInitOnce.Do(func() {
		gTargetVtbl = dropTargetVtbl{
			QueryInterface: syscall.NewCallback(dtQueryInterface),
			AddRef:         syscall.NewCallback(dtAddRef),
			Release:        syscall.NewCallback(dtRelease),
			DragEnter:      syscall.NewCallback(dtDragEnter),
			DragOver:       syscall.NewCallback(dtDragOver),
			DragLeave:      syscall.NewCallback(dtDragLeave),
			Drop:           syscall.NewCallback(dtDrop),
		}
		gDropTarget = comDropTarget{vtbl: &gTargetVtbl, ref: 1}

		gSourceVtbl = dropSourceVtbl{
			QueryInterface:    syscall.NewCallback(dsQueryInterface),
			AddRef:            syscall.NewCallback(dsAddRef),
			Release:           syscall.NewCallback(dsRelease),
			QueryContinueDrag: syscall.NewCallback(dsQueryContinueDrag),
			GiveFeedback:      syscall.NewCallback(dsGiveFeedback),
		}
		gDropSource = comDropSource{vtbl: &gSourceVtbl, ref: 1}

		gDataVtbl = dataObjectVtbl{
			QueryInterface:        syscall.NewCallback(doQueryInterface),
			AddRef:                syscall.NewCallback(doAddRef),
			Release:               syscall.NewCallback(doRelease),
			GetData:               syscall.NewCallback(doGetData),
			GetDataHere:           syscall.NewCallback(doNotImpl3),
			QueryGetData:          syscall.NewCallback(doQueryGetData),
			GetCanonicalFormatEtc: syscall.NewCallback(doNotImpl3),
			SetData:               syscall.NewCallback(doNotImpl4),
			EnumFormatEtc:         syscall.NewCallback(doEnumFormatEtc),
			DAdvise:               syscall.NewCallback(doNotImpl5),
			DUnadvise:             syscall.NewCallback(doNotImpl2),
			EnumDAdvise:           syscall.NewCallback(doNotImpl2),
		}
		gDataObject = comStaticDataObject{vtbl: &gDataVtbl, ref: 1}
	})
}

func guidEqual(ptr uintptr, target *comGUID) bool {
	if ptr == 0 {
		return false
	}
	g := (*comGUID)(unsafe.Pointer(ptr))
	return *g == *target
}

// ───────────── IDropTarget callbacks ─────────────

func dtQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return eNoInterface
	}
	if guidEqual(riid, &iidIUnknown) || guidEqual(riid, &iidIDropTarget) {
		*(*uintptr)(unsafe.Pointer(ppv)) = this
		dtAddRef(this)
		return sOK
	}
	*(*uintptr)(unsafe.Pointer(ppv)) = 0
	return eNoInterface
}

func dtAddRef(this uintptr) uintptr {
	obj := (*comDropTarget)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&obj.ref, 1))
}

func dtRelease(this uintptr) uintptr {
	obj := (*comDropTarget)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&obj.ref, -1))
}

// Windows x64 ABI passes 8-byte POINTL by value in a single register (ptPacked).
func dtDragEnter(_, pDataObj, _, _, pdwEffect uintptr) uintptr {
	if pdwEffect != 0 {
		*(*uint32)(unsafe.Pointer(pdwEffect)) = dropEffectCopy
	}
	winBeMu.Lock()
	b := winBe
	winBeMu.Unlock()
	if b != nil && pDataObj != 0 {
		if payload, ok := extractFromIDataObject(pDataObj); ok {
			b.deliverCaptured(payload)
		}
	}
	return sOK
}

func dtDragOver(_, _, _, pdwEffect uintptr) uintptr {
	if pdwEffect != 0 {
		*(*uint32)(unsafe.Pointer(pdwEffect)) = dropEffectCopy
	}
	return sOK
}

func dtDragLeave(_ uintptr) uintptr {
	return sOK
}

func dtDrop(_, _, _, _, pdwEffect uintptr) uintptr {
	// Never consume the source drop locally so source files are never moved or deleted.
	if pdwEffect != 0 {
		*(*uint32)(unsafe.Pointer(pdwEffect)) = dropEffectNone
	}
	return sOK
}

// ───────────── IDropSource callbacks ─────────────

func dsQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return eNoInterface
	}
	if guidEqual(riid, &iidIUnknown) || guidEqual(riid, &iidIDropSource) {
		*(*uintptr)(unsafe.Pointer(ppv)) = this
		dsAddRef(this)
		return sOK
	}
	*(*uintptr)(unsafe.Pointer(ppv)) = 0
	return eNoInterface
}

func dsAddRef(this uintptr) uintptr {
	obj := (*comDropSource)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&obj.ref, 1))
}

func dsRelease(this uintptr) uintptr {
	obj := (*comDropSource)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&obj.ref, -1))
}

func dsQueryContinueDrag(_, fEscapePressed, grfKeyState uintptr) uintptr {
	winBeMu.Lock()
	b := winBe
	winBeMu.Unlock()
	if b != nil {
		b.targetQueryCalls.Add(1)
	}
	if fEscapePressed != 0 || (b != nil && b.targetCancel.Load()) {
		return dragDropSCancel
	}
	if b != nil {
		b.mu.Lock()
		leftFn := b.physicalLeftDownFn
		b.mu.Unlock()
		if leftFn != nil {
			if leftFn() {
				return sOK
			}
			return dragDropSDrop
		}
	}
	if (uint32(grfKeyState) & mkLButton) == 0 {
		return dragDropSDrop
	}
	return sOK
}

func dsGiveFeedback(_, _ uintptr) uintptr {
	return dragDropSUseDefaultCursors
}

// ───────────── Pure-Go fallback IDataObject callbacks (text, image, CF_HDROP fallback) ─────────────

func doQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return eNoInterface
	}
	if guidEqual(riid, &iidIUnknown) || guidEqual(riid, &iidIDataObject) {
		*(*uintptr)(unsafe.Pointer(ppv)) = this
		doAddRef(this)
		return sOK
	}
	*(*uintptr)(unsafe.Pointer(ppv)) = 0
	return eNoInterface
}

func doAddRef(this uintptr) uintptr {
	obj := (*comStaticDataObject)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&obj.ref, 1))
}

func doRelease(this uintptr) uintptr {
	obj := (*comStaticDataObject)(unsafe.Pointer(this))
	return uintptr(atomic.AddInt32(&obj.ref, -1))
}

func doQueryGetData(_, pFormatEtc uintptr) uintptr {
	if pFormatEtc == 0 {
		return dvEFormatEtc
	}
	fe := (*formatEtc)(unsafe.Pointer(pFormatEtc))
	if fe.tymed&tymedHGlobal == 0 {
		return dvEFormatEtc
	}
	gDataMu.RLock()
	defer gDataMu.RUnlock()
	for _, entry := range gStaticFmts {
		if entry.format == fe.cfFormat {
			return sOK
		}
	}
	return dvEFormatEtc
}

func doGetData(_, pFormatEtc, pMedium uintptr) uintptr {
	if pFormatEtc == 0 || pMedium == 0 {
		return dvEFormatEtc
	}
	fe := (*formatEtc)(unsafe.Pointer(pFormatEtc))
	if fe.tymed&tymedHGlobal == 0 {
		return dvEFormatEtc
	}
	gDataMu.RLock()
	var data []byte
	for _, entry := range gStaticFmts {
		if entry.format == fe.cfFormat {
			data = entry.data
			break
		}
	}
	gDataMu.RUnlock()
	if len(data) == 0 {
		return dvEFormatEtc
	}

	hMem, _, _ := procGlobalAllocDnd.Call(gmemMoveableDnd, uintptr(len(data)))
	if hMem == 0 {
		return dvEFormatEtc
	}
	ptr, _, _ := procGlobalLockDnd.Call(hMem)
	if ptr == 0 {
		return dvEFormatEtc
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data))
	copy(dst, data)
	procGlobalUnlockDnd.Call(hMem)

	med := (*stgMedium)(unsafe.Pointer(pMedium))
	med.tymed = tymedHGlobal
	med.data = hMem
	med.pUnkForRelease = 0
	return sOK
}

func doEnumFormatEtc(_, dwDirection, ppEnum uintptr) uintptr {
	if uint32(dwDirection) != dataDirGet || ppEnum == 0 || procSHCreateStdEnumFmtEtc.Find() != nil {
		return eNotImpl
	}
	gDataMu.RLock()
	fmts := make([]formatEtc, 0, len(gStaticFmts))
	for _, e := range gStaticFmts {
		fmts = append(fmts, formatEtc{
			cfFormat: e.format,
			dwAspect: dvAspectContent,
			lindex:   -1,
			tymed:    tymedHGlobal,
		})
	}
	gDataMu.RUnlock()
	if len(fmts) == 0 {
		return eNotImpl
	}
	hr, _, _ := procSHCreateStdEnumFmtEtc.Call(
		uintptr(len(fmts)),
		uintptr(unsafe.Pointer(&fmts[0])),
		ppEnum,
	)
	return hr
}

func doNotImpl2(_, _ uintptr) uintptr          { return eNotImpl }
func doNotImpl3(_, _, _ uintptr) uintptr       { return eNotImpl }
func doNotImpl4(_, _, _, _ uintptr) uintptr    { return eNotImpl }
func doNotImpl5(_, _, _, _, _ uintptr) uintptr { return eNotImpl }

// ───────────── IDataObject Extraction & Construction ─────────────

func callDataObjectGetData(pDataObj uintptr, cf uint16) ([]byte, bool) {
	if pDataObj == 0 {
		return nil, false
	}
	vtbl := *(*uintptr)(unsafe.Pointer(pDataObj))
	if vtbl == 0 {
		return nil, false
	}
	// IDataObject::GetData is vtable index 3.
	getDataFn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), 3*unsafe.Sizeof(uintptr(0))))
	if getDataFn == 0 {
		return nil, false
	}

	fe := formatEtc{
		cfFormat: cf,
		dwAspect: dvAspectContent,
		lindex:   -1,
		tymed:    tymedHGlobal,
	}
	var med stgMedium
	hr, _, _ := syscall.SyscallN(getDataFn, pDataObj, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&med)))
	if hr != sOK || med.tymed != tymedHGlobal || med.data == 0 {
		return nil, false
	}
	defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(&med)))

	size, _, _ := procGlobalSizeDnd.Call(med.data)
	if size == 0 {
		return nil, false
	}
	ptr, _, _ := procGlobalLockDnd.Call(med.data)
	if ptr == 0 {
		return nil, false
	}
	defer procGlobalUnlockDnd.Call(med.data)

	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size))
	out := make([]byte, len(src))
	copy(out, src)
	return out, true
}

func extractFilesFromIDataObject(pDataObj uintptr) ([]string, bool) {
	vtbl := *(*uintptr)(unsafe.Pointer(pDataObj))
	if vtbl == 0 {
		return nil, false
	}
	getDataFn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), 3*unsafe.Sizeof(uintptr(0))))
	fe := formatEtc{
		cfFormat: cfHDropDnd,
		dwAspect: dvAspectContent,
		lindex:   -1,
		tymed:    tymedHGlobal,
	}
	var med stgMedium
	hr, _, _ := syscall.SyscallN(getDataFn, pDataObj, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&med)))
	if hr != sOK || med.tymed != tymedHGlobal || med.data == 0 {
		return nil, false
	}
	defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(&med)))

	count, _, _ := procDragQueryFileWDnd.Call(med.data, 0xFFFFFFFF, 0, 0)
	if count == 0 {
		return nil, false
	}
	files := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		buf := make([]uint16, 1024)
		n, _, _ := procDragQueryFileWDnd.Call(med.data, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 {
			files = append(files, syscall.UTF16ToString(buf[:n]))
		}
	}
	return files, len(files) > 0
}

func extractFromIDataObject(pDataObj uintptr) (Payload, bool) {
	if files, ok := extractFilesFromIDataObject(pDataObj); ok {
		return Payload{Kind: proto.ClipKindFiles, Files: files}, true
	}
	if pngFmt := getPNGClipFormat(); pngFmt != 0 {
		if raw, ok := callDataObjectGetData(pDataObj, pngFmt); ok && len(raw) > 0 {
			return Payload{Kind: proto.ClipKindImage, Data: raw}, true
		}
	}
	if dib, ok := callDataObjectGetData(pDataObj, cfDIBDnd); ok && len(dib) >= 40 {
		if pngBytes, err := clip.DIBToPNG(dib); err == nil && len(pngBytes) > 0 {
			return Payload{Kind: proto.ClipKindImage, Data: pngBytes}, true
		}
	}
	if rawText, ok := callDataObjectGetData(pDataObj, cfUnicodeTextDnd); ok && len(rawText) >= 2 {
		u16 := unsafe.Slice((*uint16)(unsafe.Pointer(&rawText[0])), len(rawText)/2)
		n := 0
		for n < len(u16) && u16[n] != 0 {
			n++
		}
		if n > 0 {
			return Payload{Kind: proto.ClipKindText, Data: []byte(string(utf16.Decode(u16[:n])))}, true
		}
	}
	return Payload{}, false
}

// buildShellFileDataObject uses Windows Shell SHCreateDataObject for native icons, previews and 100% app compatibility.
func buildShellFileDataObject(files []string) (uintptr, bool) {
	if len(files) == 0 || procSHCreateDataObject.Find() != nil || procSHParseDisplayName.Find() != nil || procILFindLastID.Find() != nil {
		return 0, false
	}

	// Ensure all files share the same parent folder (guaranteed for our drag-<id> staging dir).
	parentDir := ""
	for _, f := range files {
		idx := -1
		for i := len(f) - 1; i >= 0; i-- {
			if f[i] == '\\' || f[i] == '/' {
				idx = i
				break
			}
		}
		if idx <= 0 {
			return 0, false
		}
		dir := f[:idx]
		if parentDir == "" {
			parentDir = dir
		} else if parentDir != dir {
			return 0, false
		}
	}

	parentPtr, err := syscall.UTF16PtrFromString(parentDir)
	if err != nil {
		return 0, false
	}
	var parentPidl uintptr
	hr, _, _ := procSHParseDisplayName.Call(uintptr(unsafe.Pointer(parentPtr)), 0, uintptr(unsafe.Pointer(&parentPidl)), 0, 0)
	if hr != sOK || parentPidl == 0 {
		return 0, false
	}
	defer procCoTaskMemFree.Call(parentPidl)

	fullPidls := make([]uintptr, 0, len(files))
	childPidls := make([]uintptr, 0, len(files))
	defer func() {
		for _, p := range fullPidls {
			procCoTaskMemFree.Call(p)
		}
	}()

	for _, f := range files {
		fp, err := syscall.UTF16PtrFromString(f)
		if err != nil {
			continue
		}
		var pidl uintptr
		hr, _, _ := procSHParseDisplayName.Call(uintptr(unsafe.Pointer(fp)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
		if hr != sOK || pidl == 0 {
			continue
		}
		fullPidls = append(fullPidls, pidl)
		last, _, _ := procILFindLastID.Call(pidl)
		if last != 0 {
			childPidls = append(childPidls, last)
		}
	}
	if len(childPidls) == 0 {
		return 0, false
	}

	var pDataObj uintptr
	hr, _, _ = procSHCreateDataObject.Call(
		parentPidl,
		uintptr(len(childPidls)),
		uintptr(unsafe.Pointer(&childPidls[0])),
		0,
		uintptr(unsafe.Pointer(&iidIDataObject)),
		uintptr(unsafe.Pointer(&pDataObj)),
	)
	if hr != sOK || pDataObj == 0 {
		return 0, false
	}
	return pDataObj, true
}

func releaseCOMObject(p uintptr) {
	if p == 0 {
		return
	}
	vtbl := *(*uintptr)(unsafe.Pointer(p))
	if vtbl == 0 {
		return
	}
	relFn := *(*uintptr)(unsafe.Add(unsafe.Pointer(vtbl), 2*unsafe.Sizeof(uintptr(0))))
	if relFn != 0 {
		syscall.SyscallN(relFn, p)
	}
}

func prepareStaticDataObject(payload Payload) uintptr {
	var fmts []staticFormatEntry
	switch payload.Kind {
	case proto.ClipKindFiles:
		var u16 []uint16
		for _, f := range payload.Files {
			u16 = append(u16, utf16.Encode([]rune(f))...)
			u16 = append(u16, 0)
		}
		u16 = append(u16, 0)
		buf := make([]byte, 20+len(u16)*2)
		buf[0] = 20 // DROPFILES.pFiles = 20
		buf[16] = 1 // DROPFILES.fWide = TRUE
		dst := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[20])), len(u16))
		copy(dst, u16)
		fmts = append(fmts, staticFormatEntry{format: cfHDropDnd, data: buf})
	case proto.ClipKindImage:
		if pngFmt := getPNGClipFormat(); pngFmt != 0 {
			fmts = append(fmts, staticFormatEntry{format: pngFmt, data: append([]byte(nil), payload.Data...)})
		}
		if dib, err := clip.PNGToDIB(payload.Data); err == nil && len(dib) > 0 {
			fmts = append(fmts, staticFormatEntry{format: cfDIBDnd, data: dib})
		}
	case proto.ClipKindText:
		u16 := utf16.Encode([]rune(string(payload.Data)))
		u16 = append(u16, 0)
		raw := make([]byte, len(u16)*2)
		dst := unsafe.Slice((*uint16)(unsafe.Pointer(&raw[0])), len(u16))
		copy(dst, u16)
		fmts = append(fmts, staticFormatEntry{format: cfUnicodeTextDnd, data: raw})
	}
	gDataMu.Lock()
	gStaticFmts = fmts
	gDataMu.Unlock()
	return uintptr(unsafe.Pointer(&gDataObject))
}

// ───────────── STA Thread & Dual Invisible Windows Backend ─────────────

type windowsBackend struct {
	mu            sync.Mutex
	started       bool
	catcherHwnd   uintptr
	initiatorHwnd uintptr
	ghostHwnd     uintptr
	ghostText     string
	ghostW        int32
	progressHwnd  uintptr
	progressTitle string
	progressSub   string
	progressPct   int
	progressState int
	jobs          chan func()
	stopCh        chan struct{}

	probeCh     chan Payload
	probeActive bool

	physicalLeftDownFn func() bool

	targetActive     atomic.Bool
	targetCancel     atomic.Bool
	targetQueryCalls atomic.Int32
}

// NewBackend returns the Windows pure-Go OLE/COM dual-window drag-and-drop backend.
func NewBackend() Backend {
	return &windowsBackend{
		jobs:   make(chan func(), 32),
		stopCh: make(chan struct{}),
	}
}

func (b *windowsBackend) SetPhysicalLeftDownFunc(fn func() bool) {
	b.mu.Lock()
	b.physicalLeftDownFn = fn
	b.mu.Unlock()
}

func (b *windowsBackend) Start(ctx context.Context) error {
	initCOMSingletons()

	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return nil
	}
	b.started = true
	b.mu.Unlock()

	winBeMu.Lock()
	winBe = b
	winBeMu.Unlock()

	ready := make(chan error, 1)
	go b.staLoop(ready)

	go func() {
		select {
		case <-ctx.Done():
			b.Stop()
		case <-b.stopCh:
		}
	}()

	return <-ready
}

func (b *windowsBackend) Stop() {
	b.mu.Lock()
	if !b.started {
		b.mu.Unlock()
		return
	}
	b.started = false
	hwnd := b.catcherHwnd
	b.mu.Unlock()

	select {
	case <-b.stopCh:
	default:
		close(b.stopCh)
	}
	if hwnd != 0 {
		procPostMessageWDnd.Call(hwnd, wmAppQuitDnd, 0, 0)
	}
	winBeMu.Lock()
	if winBe == b {
		winBe = nil
	}
	winBeMu.Unlock()
}

func (b *windowsBackend) postSTA(fn func()) bool {
	b.mu.Lock()
	hwnd := b.catcherHwnd
	started := b.started
	b.mu.Unlock()
	if !started || hwnd == 0 {
		return false
	}
	select {
	case b.jobs <- fn:
		procPostMessageWDnd.Call(hwnd, wmAppJob, 0, 0)
		return true
	default:
		return false
	}
}

func (b *windowsBackend) staLoop(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const dpiPerMonitorV2 = ^uintptr(3)
	if procSetThreadDpiAwareDnd.Find() == nil {
		procSetThreadDpiAwareDnd.Call(dpiPerMonitorV2)
	}

	hr, _, _ := procOleInitialize.Call(0)
	if hr != sOK && hr != sFalse {
		ready <- errors.New("OleInitialize failed")
		return
	}
	defer procOleUninitialize.Call()

	hInst, _, _ := procGetModuleHandleWDnd.Call(0)
	catcherClass, _ := syscall.UTF16PtrFromString("MiniKVMDndCatcher")
	initClass, _ := syscall.UTF16PtrFromString("MiniKVMDndInitiator")
	ghostClass, _ := syscall.UTF16PtrFromString("MiniKVMDndGhost")
	progressClass, _ := syscall.UTF16PtrFromString("MiniKVMDndProgress")

	cwc := dndWndClassExW{
		CbSize:        uint32(unsafe.Sizeof(dndWndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(catcherWndProc),
		HInstance:     hInst,
		LpszClassName: catcherClass,
	}
	procRegisterClassExWDnd.Call(uintptr(unsafe.Pointer(&cwc)))

	iwc := dndWndClassExW{
		CbSize:        uint32(unsafe.Sizeof(dndWndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(initiatorWndProc),
		HInstance:     hInst,
		LpszClassName: initClass,
	}
	procRegisterClassExWDnd.Call(uintptr(unsafe.Pointer(&iwc)))

	gwc := dndWndClassExW{
		CbSize:        uint32(unsafe.Sizeof(dndWndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(ghostWndProc),
		HInstance:     hInst,
		LpszClassName: ghostClass,
	}
	procRegisterClassExWDnd.Call(uintptr(unsafe.Pointer(&gwc)))

	pwc := dndWndClassExW{
		CbSize:        uint32(unsafe.Sizeof(dndWndClassExW{})),
		LpfnWndProc:   syscall.NewCallback(progressWndProc),
		HInstance:     hInst,
		LpszClassName: progressClass,
	}
	procRegisterClassExWDnd.Call(uintptr(unsafe.Pointer(&pwc)))

	catcherExStyle := uintptr(wsExTopMostDnd | wsExToolWindowDnd | wsExLayeredDnd | wsExNoActivateDnd)
	// Initiator 不加 WS_EX_NOACTIVATE，供 DoDragDrop 启动前短暂取得前台焦点，保证 OLE 内部 SetCapture 生效。
	initExStyle := uintptr(wsExTopMostDnd | wsExToolWindowDnd | wsExLayeredDnd)
	ghostExStyle := uintptr(wsExTopMostDnd | wsExToolWindowDnd | wsExLayeredDnd | wsExTransparentDnd | wsExNoActivateDnd)

	catcherHwnd, _, _ := procCreateWindowExWDnd.Call(
		catcherExStyle, uintptr(unsafe.Pointer(catcherClass)), 0, uintptr(wsPopupDnd),
		0, 0, 64, 64, 0, 0, hInst, 0,
	)
	initHwnd, _, _ := procCreateWindowExWDnd.Call(
		initExStyle, uintptr(unsafe.Pointer(initClass)), 0, uintptr(wsPopupDnd),
		0, 0, 1, 1, 0, 0, hInst, 0,
	)
	ghostHwnd, _, _ := procCreateWindowExWDnd.Call(
		ghostExStyle, uintptr(unsafe.Pointer(ghostClass)), 0, uintptr(wsPopupDnd),
		0, 0, uintptr(ghostMinWidthDnd), uintptr(ghostHeightDnd), 0, 0, hInst, 0,
	)
	progressHwnd, _, _ := procCreateWindowExWDnd.Call(
		ghostExStyle, uintptr(unsafe.Pointer(progressClass)), 0, uintptr(wsPopupDnd),
		0, 0, uintptr(progressWidthDnd), uintptr(progressHeightDnd), 0, 0, hInst, 0,
	)
	if catcherHwnd == 0 || initHwnd == 0 || ghostHwnd == 0 || progressHwnd == 0 {
		if catcherHwnd != 0 {
			procDestroyWindowDnd.Call(catcherHwnd)
		}
		if initHwnd != 0 {
			procDestroyWindowDnd.Call(initHwnd)
		}
		if ghostHwnd != 0 {
			procDestroyWindowDnd.Call(ghostHwnd)
		}
		if progressHwnd != 0 {
			procDestroyWindowDnd.Call(progressHwnd)
		}
		ready <- errors.New("CreateWindowExW for DnD windows failed")
		return
	}
	// Alpha=1: visually invisible while still participating in hit-testing & OLE drag-drop.
	procSetLayeredWinAttrDnd.Call(catcherHwnd, 0, 1, lwaAlphaDnd)
	procSetLayeredWinAttrDnd.Call(initHwnd, 0, 1, lwaAlphaDnd)
	// Ghost bubble & progress card: translucent dark UI, click-through via WS_EX_TRANSPARENT.
	procSetLayeredWinAttrDnd.Call(ghostHwnd, 0, 225, lwaAlphaDnd)
	procSetLayeredWinAttrDnd.Call(progressHwnd, 0, 236, lwaAlphaDnd)

	procRegisterDragDrop.Call(catcherHwnd, uintptr(unsafe.Pointer(&gDropTarget)))
	defer func() {
		procRevokeDragDrop.Call(catcherHwnd)
		procDestroyWindowDnd.Call(catcherHwnd)
		procDestroyWindowDnd.Call(initHwnd)
		procDestroyWindowDnd.Call(ghostHwnd)
		procDestroyWindowDnd.Call(progressHwnd)
	}()

	b.mu.Lock()
	b.catcherHwnd = catcherHwnd
	b.initiatorHwnd = initHwnd
	b.ghostHwnd = ghostHwnd
	b.progressHwnd = progressHwnd
	b.mu.Unlock()
	ready <- nil

	var m dndMsg
	for {
		ret, _, _ := procGetMessageWDnd.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessageDnd.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageWDnd.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func catcherWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return maNoActivate
	case wmAppJob:
		winBeMu.Lock()
		b := winBe
		winBeMu.Unlock()
		if b != nil {
			for {
				select {
				case fn := <-b.jobs:
					fn()
				default:
					return 0
				}
			}
		}
		return 0
	case wmAppQuitDnd:
		procPostQuitMessageDnd.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcWDnd.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func initiatorWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmMouseActivate {
		return maActivate
	}
	ret, _, _ := procDefWindowProcWDnd.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func sendInjectedMouseMove(dx, dy int32) {
	var mv dndMouseInput
	mv.Type = inputMouseDnd
	mv.Mi.Dx = dx
	mv.Mi.Dy = dy
	mv.Mi.DwFlags = mouseMoveDnd
	mv.Mi.DwExtraInfo = miniKVMInjectedTagDnd
	procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&mv)), unsafe.Sizeof(mv))
}

func sendInjectedMouseBtn(flag uint32) bool {
	var in dndMouseInput
	in.Type = inputMouseDnd
	in.Mi.DwFlags = flag
	in.Mi.DwExtraInfo = miniKVMInjectedTagDnd
	ret, _, _ := procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	return ret != 0
}

func sendInjectedLeftDownUpPair() {
	var ins [2]dndMouseInput
	ins[0].Type = inputMouseDnd
	ins[0].Mi.DwFlags = mouseLeftDownDnd
	ins[0].Mi.DwExtraInfo = miniKVMInjectedTagDnd
	ins[1].Type = inputMouseDnd
	ins[1].Mi.DwFlags = mouseLeftUpDnd
	ins[1].Mi.DwExtraInfo = miniKVMInjectedTagDnd
	procSendInputDnd.Call(2, uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(ins[0]))
}

func isKernelLeftButtonDown() bool {
	ret, _, _ := procGetAsyncKeyStateDnd.Call(0x01) // VK_LBUTTON
	return (ret & 0x8000) != 0
}

func threadHasMouseCapture(tid uintptr) bool {
	if tid == 0 {
		return false
	}
	var gti dndGUIThreadInfo
	gti.CbSize = uint32(unsafe.Sizeof(gti))
	ret, _, _ := procGetGUIThreadInfoDnd.Call(tid, uintptr(unsafe.Pointer(&gti)))
	return ret != 0 && gti.HwndCapture != 0
}

func sendInjectedEscape() {
	var down, up dndKeybdInput
	down.Type = inputKeybdDnd
	down.Ki.WVk = vkEscapeDnd
	down.Ki.DwExtraInfo = miniKVMInjectedTagDnd
	up.Type = inputKeybdDnd
	up.Ki.WVk = vkEscapeDnd
	up.Ki.DwFlags = keyUpDnd
	up.Ki.DwExtraInfo = miniKVMInjectedTagDnd
	procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&down)), unsafe.Sizeof(down))
	procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&up)), unsafe.Sizeof(up))
}

// activateSTAWindowForDrag 将 STA 线程的屏外 1x1 发起窗短暂设为前台，确保 ole32 DoDragDrop 内部 SetCapture 能接管全屏鼠标事件。
func activateSTAWindowForDrag(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	procReleaseCaptureDnd.Call()
	offscreen := int32(-32000)
	procSetWindowPosDnd.Call(hwnd, hwndTopMostDnd, uintptr(offscreen), uintptr(offscreen), 1, 1, swpShowWindowDnd)
	procShowWindowDnd.Call(hwnd, swShowDnd)

	fgHwnd, _, _ := procGetForegroundWindowDnd.Call()
	curTid, _, _ := procGetCurrentThreadIdDnd.Call()
	var fgTid uintptr
	if fgHwnd != 0 && fgHwnd != hwnd {
		fgTid, _, _ = procGetWindowThreadProcessIdDnd.Call(fgHwnd, 0)
	}
	attached := false
	if fgTid != 0 && curTid != 0 && fgTid != curTid {
		ret, _, _ := procAttachThreadInputDnd.Call(curTid, fgTid, 1)
		attached = ret != 0
	}
	procSetForegroundWindowDnd.Call(hwnd)
	procBringWindowToTopDnd.Call(hwnd)
	procSetActiveWindowDnd.Call(hwnd)
	if attached {
		procAttachThreadInputDnd.Call(curTid, fgTid, 0)
	}
	nowFg, _, _ := procGetForegroundWindowDnd.Call()
	return nowFg == hwnd
}

func ghostWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return maNoActivate
	case wmEraseBkgndDnd:
		return 1
	case wmPaintDnd:
		var ps dndPaintStruct
		hdc, _, _ := procBeginPaintDnd.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			var rc dndRect
			procGetClientRectDnd.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

			// Dark rounded capsule (#1E2024 fill, #4E545A 1px border).
			brush, _, _ := procCreateSolidBrushDnd.Call(0x0024201E)
			pen, _, _ := procCreatePenDnd.Call(psSolidDnd, 1, 0x005A544E)
			oldBrush, _, _ := procSelectObjectDnd.Call(hdc, brush)
			oldPen, _, _ := procSelectObjectDnd.Call(hdc, pen)
			procRoundRectDnd.Call(hdc, 0, 0, uintptr(rc.Right), uintptr(rc.Bottom), 16, 16)

			fontFace, _ := syscall.UTF16PtrFromString("Microsoft YaHei")
			negHeight := int32(-14)
			font, _, _ := procCreateFontWDnd.Call(
				uintptr(negHeight), 0, 0, 0, fwMediumDnd, 0, 0, 0,
				1, 0, 0, 5, 0, uintptr(unsafe.Pointer(fontFace)),
			)
			oldFont, _, _ := procSelectObjectDnd.Call(hdc, font)
			procSetBkModeDnd.Call(hdc, transparentBkDnd)
			procSetTextColorDnd.Call(hdc, 0x00FFFFFF)

			winBeMu.Lock()
			b := winBe
			winBeMu.Unlock()
			var label string
			if b != nil {
				b.mu.Lock()
				label = b.ghostText
				b.mu.Unlock()
			}
			if label != "" {
				u16 := utf16.Encode([]rune(label))
				if len(u16) > 0 {
					textRc := dndRect{
						Left:   12,
						Top:    0,
						Right:  rc.Right - 12,
						Bottom: rc.Bottom,
					}
					procDrawTextWDnd.Call(
						hdc,
						uintptr(unsafe.Pointer(&u16[0])),
						uintptr(len(u16)),
						uintptr(unsafe.Pointer(&textRc)),
						dtVCenterDnd|dtSingleLineDnd|dtEndEllipsisDnd,
					)
				}
			}

			procSelectObjectDnd.Call(hdc, oldFont)
			procSelectObjectDnd.Call(hdc, oldBrush)
			procSelectObjectDnd.Call(hdc, oldPen)
			if font != 0 {
				procDeleteObjectDnd.Call(font)
			}
			if brush != 0 {
				procDeleteObjectDnd.Call(brush)
			}
			if pen != 0 {
				procDeleteObjectDnd.Call(pen)
			}
			procEndPaintDnd.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	}
	ret, _, _ := procDefWindowProcWDnd.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func progressWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return maNoActivate
	case wmEraseBkgndDnd:
		return 1
	case wmPaintDnd:
		var ps dndPaintStruct
		hdc, _, _ := procBeginPaintDnd.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			var rc dndRect
			procGetClientRectDnd.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

			// Dark rounded card (#1C1E22 fill, #4B5058 border; COLORREF is 0x00BBGGRR).
			bgBrush, _, _ := procCreateSolidBrushDnd.Call(0x00221E1C)
			bgPen, _, _ := procCreatePenDnd.Call(psSolidDnd, 1, 0x0058504B)
			oldBrush, _, _ := procSelectObjectDnd.Call(hdc, bgBrush)
			oldPen, _, _ := procSelectObjectDnd.Call(hdc, bgPen)
			procRoundRectDnd.Call(hdc, 0, 0, uintptr(rc.Right), uintptr(rc.Bottom), 18, 18)

			winBeMu.Lock()
			b := winBe
			winBeMu.Unlock()
			var title, sub string
			var pct, state int
			if b != nil {
				b.mu.Lock()
				title = b.progressTitle
				sub = b.progressSub
				pct = b.progressPct
				state = b.progressState
				b.mu.Unlock()
			}
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}

			// Progress track & colored fill bar.
			trackL, trackT, trackR, trackB := int32(14), int32(36), rc.Right-14, int32(44)
			trackBrush, _, _ := procCreateSolidBrushDnd.Call(0x00443E3A)
			trackPen, _, _ := procCreatePenDnd.Call(psSolidDnd, 1, 0x00443E3A)
			procSelectObjectDnd.Call(hdc, trackBrush)
			procSelectObjectDnd.Call(hdc, trackPen)
			procRoundRectDnd.Call(hdc, uintptr(trackL), uintptr(trackT), uintptr(trackR), uintptr(trackB), 6, 6)

			fillColor := uintptr(0x00FF840A) // #0A84FF in BGR
			pctLabel := fmt.Sprintf("%d%%", pct)
			pctColor := uintptr(0x00ECECEC)
			if state > 0 {
				fillColor = 0x0058D130 // #30D158 green
				pctLabel = "✓"
				pctColor = fillColor
			} else if state < 0 {
				fillColor = 0x003A45FF // #FF453A red
				pctLabel = "✕"
				pctColor = fillColor
			}
			fillW := (trackR - trackL) * int32(pct) / 100
			if pct > 0 && fillW < 8 {
				fillW = 8
			}
			fillBrush, _, _ := procCreateSolidBrushDnd.Call(fillColor)
			fillPen, _, _ := procCreatePenDnd.Call(psSolidDnd, 1, fillColor)
			if fillW > 0 {
				procSelectObjectDnd.Call(hdc, fillBrush)
				procSelectObjectDnd.Call(hdc, fillPen)
				procRoundRectDnd.Call(hdc, uintptr(trackL), uintptr(trackT), uintptr(trackL+fillW), uintptr(trackB), 6, 6)
			}

			fontFace, _ := syscall.UTF16PtrFromString("Microsoft YaHei")
			hTitle := int32(-14)
			titleFont, _, _ := procCreateFontWDnd.Call(
				uintptr(hTitle), 0, 0, 0, fwSemiBoldDnd, 0, 0, 0,
				1, 0, 0, 5, 0, uintptr(unsafe.Pointer(fontFace)),
			)
			hSub := int32(-12)
			subFont, _, _ := procCreateFontWDnd.Call(
				uintptr(hSub), 0, 0, 0, fwMediumDnd, 0, 0, 0,
				1, 0, 0, 5, 0, uintptr(unsafe.Pointer(fontFace)),
			)

			procSetBkModeDnd.Call(hdc, transparentBkDnd)
			oldFont, _, _ := procSelectObjectDnd.Call(hdc, titleFont)
			procSetTextColorDnd.Call(hdc, 0x00FFFFFF)
			if title != "" {
				u16 := utf16.Encode([]rune(title))
				if len(u16) > 0 {
					tRc := dndRect{Left: 14, Top: 10, Right: rc.Right - 64, Bottom: 30}
					procDrawTextWDnd.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)), uintptr(unsafe.Pointer(&tRc)), dtVCenterDnd|dtSingleLineDnd|dtEndEllipsisDnd)
				}
			}
			procSetTextColorDnd.Call(hdc, pctColor)
			if u16 := utf16.Encode([]rune(pctLabel)); len(u16) > 0 {
				pRc := dndRect{Left: rc.Right - 62, Top: 10, Right: rc.Right - 14, Bottom: 30}
				procDrawTextWDnd.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)), uintptr(unsafe.Pointer(&pRc)), dtRightDnd|dtVCenterDnd|dtSingleLineDnd)
			}

			procSelectObjectDnd.Call(hdc, subFont)
			procSetTextColorDnd.Call(hdc, 0x00C0C0C4)
			if sub != "" {
				u16 := utf16.Encode([]rune(sub))
				if len(u16) > 0 {
					sRc := dndRect{Left: 14, Top: 50, Right: rc.Right - 14, Bottom: 68}
					procDrawTextWDnd.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)), uintptr(unsafe.Pointer(&sRc)), dtVCenterDnd|dtSingleLineDnd|dtEndEllipsisDnd)
				}
			}

			procSelectObjectDnd.Call(hdc, oldFont)
			procSelectObjectDnd.Call(hdc, oldBrush)
			procSelectObjectDnd.Call(hdc, oldPen)
			for _, obj := range []uintptr{titleFont, subFont, fillBrush, fillPen, trackBrush, trackPen, bgBrush, bgPen} {
				if obj != 0 {
					procDeleteObjectDnd.Call(obj)
				}
			}
			procEndPaintDnd.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	}
	ret, _, _ := procDefWindowProcWDnd.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func (b *windowsBackend) deliverCaptured(p Payload) {
	if p.Empty() {
		return
	}
	b.mu.Lock()
	ch := b.probeCh
	active := b.probeActive
	b.mu.Unlock()
	if active && ch != nil {
		select {
		case ch <- p:
		default:
		}
	}
}

func (b *windowsBackend) ProbeCapture(x, y float64, timeout time.Duration) (Payload, bool) {
	if timeout <= 0 {
		timeout = 140 * time.Millisecond
	}
	ch := make(chan Payload, 1)
	b.mu.Lock()
	b.probeCh = ch
	b.probeActive = true
	b.mu.Unlock()

	ix, iy := int32(x), int32(y)
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.catcherHwnd
		b.mu.Unlock()
		if hwnd == 0 {
			return
		}
		// 贴齐虚拟屏幕边界，并向屏幕内侧微移 2px，避免最左/最右边缘移动被边界裁剪而无法触发 DragEnter。
		vLeft, _, _ := procGetSystemMetricsDnd.Call(76)  // SM_XVIRTUALSCREEN
		vWidth, _, _ := procGetSystemMetricsDnd.Call(78) // SM_CXVIRTUALSCREEN
		vRight := int32(vLeft) + int32(vWidth) - 1
		winX := ix - 32
		nudgeDX := int32(2)
		if ix >= vRight-8 {
			winX = vRight - 63
			nudgeDX = -2
		} else if ix <= int32(vLeft)+8 {
			winX = int32(vLeft)
			nudgeDX = 2
		}
		procSetWindowPosDnd.Call(hwnd, hwndTopMostDnd, uintptr(winX), uintptr(iy-32), 64, 64, swpNoActivateDnd|swpShowWindowDnd)
		procShowWindowDnd.Call(hwnd, swShowNADnd)
		procUpdateWindowDnd.Call(hwnd)

		// 延迟 12ms 待窗口置顶命中生效后，向屏内微移 2px 触发 Windows OLE 立即回调 IDropTarget::DragEnter。
		time.AfterFunc(12*time.Millisecond, func() {
			var mv dndMouseInput
			mv.Type = inputMouseDnd
			mv.Mi.Dx = nudgeDX
			mv.Mi.DwFlags = mouseMoveDnd
			mv.Mi.DwExtraInfo = miniKVMInjectedTagDnd
			procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&mv)), unsafe.Sizeof(mv))
		})
	})

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	hideCatcher := func() {
		b.postSTA(func() {
			b.mu.Lock()
			hwnd := b.catcherHwnd
			b.mu.Unlock()
			if hwnd != 0 {
				procShowWindowDnd.Call(hwnd, swHideDnd)
			}
		})
	}

	select {
	case payload := <-ch:
		b.mu.Lock()
		b.probeActive = false
		b.probeCh = nil
		b.mu.Unlock()
		hideCatcher()
		if payload.Empty() {
			return Payload{}, false
		}
		return payload, true
	case <-timer.C:
		b.mu.Lock()
		b.probeActive = false
		b.probeCh = nil
		b.mu.Unlock()
		hideCatcher()
		return Payload{}, false
	}
}

func (b *windowsBackend) CancelSourceDrag() {
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.catcherHwnd
		b.mu.Unlock()
		if hwnd != 0 {
			procShowWindowDnd.Call(hwnd, swHideDnd)
		}
	})
	// 发一次带 MiniKVM 标记的 Escape 键优雅取消源端 DoDragDrop，防止被低级钩子转发给远端。
	sendInjectedEscape()
}

func (b *windowsBackend) BeginTargetDrag(_, _ float64, payload Payload, onEnd func(completed bool, detail string)) error {
	if payload.Empty() {
		return errors.New("empty drag payload")
	}
	if !b.targetActive.CompareAndSwap(false, true) {
		b.CancelTargetDrag()
		return errors.New("target drag already active")
	}
	b.targetCancel.Store(false)
	b.targetQueryCalls.Store(0)

	// 直接在 STA 线程启动 OLE DoDragDrop，不再依赖合成 WM_LBUTTONDOWN 命中透明窗（避免前景锁/UIPI/内核按键状态冲突超时）。
	ok := b.postSTA(func() {
		defer b.targetActive.Store(false)

		b.mu.Lock()
		hwnd := b.initiatorHwnd
		leftFn := b.physicalLeftDownFn
		b.mu.Unlock()

		if leftFn != nil && !leftFn() {
			if onEnd != nil {
				go onEnd(false, "released before DoDragDrop")
			}
			return
		}

		var pDataObj uintptr
		var needRelease bool
		if payload.Kind == proto.ClipKindFiles {
			if shellObj, ok := buildShellFileDataObject(payload.Files); ok {
				pDataObj = shellObj
				needRelease = true
			}
		}
		if pDataObj == 0 {
			pDataObj = prepareStaticDataObject(payload)
		}
		if needRelease {
			defer releaseCOMObject(pDataObj)
		}

		fgOK := activateSTAWindowForDrag(hwnd)
		if hwnd != 0 {
			defer procShowWindowDnd.Call(hwnd, swHideDnd)
		}

		staTid, _, _ := procGetCurrentThreadIdDnd.Call()
		var syncedLDown atomic.Bool
		doneCh := make(chan struct{})
		go func() {
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()

			var releaseSince time.Time
			sentUp := false
			sentPair := false
			nudged := false
			startedAt := time.Now()
			for {
				select {
				case <-doneCh:
					return
				case <-ticker.C:
					canceled := b.targetCancel.Load()
					released := leftFn != nil && !leftFn()

					// 关键：待 DoDragDrop 拿到全局鼠标捕获 (hwndCapture != 0) 后，若内核左键状态仍为 0
					// （因为物理左键按下是在 Mac 端被 WH_MOUSE_LL 吞掉的），同步补发一次 LEFTDOWN 给 DoDragDrop 内部捕获窗：
					// 1) 绝不误点桌面/其他窗口；2) 让目标窗口收到正宗 MK_LBUTTON；3) 用户松开物理左键时原生 WM_LBUTTONUP 瞬间触发 Drop，无需再点一下！
					if !canceled && !released && !syncedLDown.Load() {
						if threadHasMouseCapture(staTid) {
							if !isKernelLeftButtonDown() {
								if sendInjectedMouseBtn(mouseLeftDownDnd) {
									syncedLDown.Store(true)
								}
							}
							if !nudged {
								sendInjectedMouseMove(1, 0)
								nudged = true
							}
						} else if !nudged && time.Since(startedAt) >= 25*time.Millisecond {
							sendInjectedMouseMove(1, 0)
							nudged = true
						}
					}

					if !canceled && !released {
						continue
					}
					if releaseSince.IsZero() {
						releaseSince = time.Now()
					}
					// 松手或取消时：ole32 DoDragDrop 仅在按钮事件（而非纯 MOUSEMOVE）时可靠触发 QueryContinueDrag。
					if !sentUp && (isKernelLeftButtonDown() || syncedLDown.Load()) {
						sendInjectedMouseBtn(mouseLeftUpDnd)
						sentUp = true
						continue
					}
					// 若内核左键原本就是 0（或发完 LEFTUP 30ms 后仍未退出），向捕获窗补发成对 [LEFTDOWN, LEFTUP] 瞬间唤醒 Drop/Cancel。
					if !sentPair && (!sentUp || time.Since(releaseSince) >= 30*time.Millisecond) {
						sendInjectedLeftDownUpPair()
						sentPair = true
						continue
					}
					// 极端情况下 250ms 兜底解卡，防止永久阻塞 STA 线程。
					if time.Since(releaseSince) > 250*time.Millisecond {
						sendInjectedEscape()
						return
					}
				}
			}
		}()

		var effect uint32
		hr, _, _ := procDoDragDrop.Call(
			pDataObj,
			uintptr(unsafe.Pointer(&gDropSource)),
			uintptr(dropEffectCopy),
			uintptr(unsafe.Pointer(&effect)),
		)
		close(doneCh)

		// 若本轮曾注入过 LEFTDOWN 且用户物理左键已松开，确保内核左键状态干净归零。
		if syncedLDown.Load() && (leftFn == nil || !leftFn()) && isKernelLeftButtonDown() {
			sendInjectedMouseBtn(mouseLeftUpDnd)
		}

		if onEnd != nil {
			detail := fmt.Sprintf("hr=0x%08x effect=%d shell=%v fg=%v sync=%v q=%d", hr, effect, needRelease, fgOK, syncedLDown.Load(), b.targetQueryCalls.Load())
			go onEnd(hr == dragDropSDrop && effect != dropEffectNone, detail)
		}
	})
	if !ok {
		b.targetActive.Store(false)
		return errors.New("Windows DnD STA loop not running")
	}
	return nil
}

func (b *windowsBackend) CancelTargetDrag() {
	b.targetCancel.Store(true)
	b.mu.Lock()
	started := b.started
	b.mu.Unlock()
	if started && b.targetActive.Load() {
		sendInjectedMouseMove(1, 0)
	}
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.initiatorHwnd
		b.mu.Unlock()
		if hwnd != 0 {
			procShowWindowDnd.Call(hwnd, swHideDnd)
		}
	})
}

func ghostWidthForLabel(label string) int32 {
	w := int32(len([]rune(label))*11 + 28)
	if w < ghostMinWidthDnd {
		w = ghostMinWidthDnd
	}
	if w > ghostMaxWidthDnd {
		w = ghostMaxWidthDnd
	}
	return w
}

func clampGhostPos(x, y float64, w, h int32) (int32, int32) {
	gx, gy := int32(x)+18, int32(y)+18
	vLeft, _, _ := procGetSystemMetricsDnd.Call(76)
	vTop, _, _ := procGetSystemMetricsDnd.Call(77)
	vWidth, _, _ := procGetSystemMetricsDnd.Call(78)
	vHeight, _, _ := procGetSystemMetricsDnd.Call(79)
	if int32(vWidth) > 0 && int32(vHeight) > 0 {
		vRight := int32(vLeft) + int32(vWidth)
		vBottom := int32(vTop) + int32(vHeight)
		if gx+w > vRight-8 {
			gx = int32(x) - w - 14
		}
		if gx < int32(vLeft)+8 {
			gx = int32(vLeft) + 8
		}
		if gy+h > vBottom-8 {
			gy = int32(y) - h - 14
		}
		if gy < int32(vTop)+8 {
			gy = int32(vTop) + 8
		}
	}
	return gx, gy
}

func (b *windowsBackend) ShowGhost(x, y float64, label string) {
	w := ghostWidthForLabel(label)
	b.mu.Lock()
	b.ghostText = label
	b.ghostW = w
	b.mu.Unlock()
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.ghostHwnd
		b.mu.Unlock()
		if hwnd == 0 {
			return
		}
		gx, gy := clampGhostPos(x, y, w, ghostHeightDnd)
		procSetWindowPosDnd.Call(hwnd, hwndTopMostDnd, uintptr(gx), uintptr(gy), uintptr(w), uintptr(ghostHeightDnd), swpNoActivateDnd|swpShowWindowDnd)
		procShowWindowDnd.Call(hwnd, swShowNADnd)
		procInvalidateRectDnd.Call(hwnd, 0, 1)
		procUpdateWindowDnd.Call(hwnd)
	})
}

func (b *windowsBackend) MoveGhost(x, y float64) {
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.ghostHwnd
		w := b.ghostW
		b.mu.Unlock()
		if hwnd == 0 {
			return
		}
		if w <= 0 {
			w = ghostMinWidthDnd
		}
		gx, gy := clampGhostPos(x, y, w, ghostHeightDnd)
		procSetWindowPosDnd.Call(hwnd, hwndTopMostDnd, uintptr(gx), uintptr(gy), 0, 0, swpNoSizeDnd|swpNoActivateDnd)
	})
}

func (b *windowsBackend) HideGhost() {
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.ghostHwnd
		b.mu.Unlock()
		if hwnd != 0 {
			procShowWindowDnd.Call(hwnd, swHideDnd)
		}
	})
}

func (b *windowsBackend) PerformDropPasteAt(x, y float64) {
	b.HideGhost()

	ix, iy := int32(x), int32(y)
	procSetCursorPosDnd.Call(uintptr(ix), uintptr(iy))

	var down, up dndMouseInput
	down.Type = inputMouseDnd
	down.Mi.DwFlags = mouseLeftDownDnd
	down.Mi.DwExtraInfo = miniKVMInjectedTagDnd
	up.Type = inputMouseDnd
	up.Mi.DwFlags = mouseLeftUpDnd
	up.Mi.DwExtraInfo = miniKVMInjectedTagDnd
	procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&down)), unsafe.Sizeof(down))
	procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&up)), unsafe.Sizeof(up))

	time.Sleep(120 * time.Millisecond)

	keys := [4]dndKeybdInput{}
	keys[0].Type = inputKeybdDnd
	keys[0].Ki.WVk = vkControlDnd
	keys[0].Ki.DwExtraInfo = miniKVMInjectedTagDnd

	keys[1].Type = inputKeybdDnd
	keys[1].Ki.WVk = vkVDnd
	keys[1].Ki.DwExtraInfo = miniKVMInjectedTagDnd

	keys[2].Type = inputKeybdDnd
	keys[2].Ki.WVk = vkVDnd
	keys[2].Ki.DwFlags = keyUpDnd
	keys[2].Ki.DwExtraInfo = miniKVMInjectedTagDnd

	keys[3].Type = inputKeybdDnd
	keys[3].Ki.WVk = vkControlDnd
	keys[3].Ki.DwFlags = keyUpDnd
	keys[3].Ki.DwExtraInfo = miniKVMInjectedTagDnd

	for i := range keys {
		procSendInputDnd.Call(1, uintptr(unsafe.Pointer(&keys[i])), unsafe.Sizeof(keys[i]))
		if i < len(keys)-1 {
			time.Sleep(15 * time.Millisecond)
		}
	}
}

func (b *windowsBackend) ShowProgress(title, subtitle string, percent int, state int) {
	b.mu.Lock()
	b.progressTitle = title
	b.progressSub = subtitle
	b.progressPct = percent
	b.progressState = state
	b.mu.Unlock()
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.progressHwnd
		b.mu.Unlock()
		if hwnd == 0 {
			return
		}
		var wa dndRect
		var px, py int32
		if ret, _, _ := procSystemParametersInfoWDnd.Call(spiGetWorkAreaDnd, 0, uintptr(unsafe.Pointer(&wa)), 0); ret != 0 && wa.Right > wa.Left && wa.Bottom > wa.Top {
			px = wa.Right - progressWidthDnd - 16
			py = wa.Bottom - progressHeightDnd - 16
		} else {
			sw, _, _ := procGetSystemMetricsDnd.Call(0)
			sh, _, _ := procGetSystemMetricsDnd.Call(1)
			px = int32(sw) - progressWidthDnd - 16
			py = int32(sh) - progressHeightDnd - 56
		}
		procSetWindowPosDnd.Call(hwnd, hwndTopMostDnd, uintptr(px), uintptr(py), uintptr(progressWidthDnd), uintptr(progressHeightDnd), swpNoActivateDnd|swpShowWindowDnd)
		procShowWindowDnd.Call(hwnd, swShowNADnd)
		procInvalidateRectDnd.Call(hwnd, 0, 1)
		procUpdateWindowDnd.Call(hwnd)
	})
}

func (b *windowsBackend) HideProgress() {
	b.postSTA(func() {
		b.mu.Lock()
		hwnd := b.progressHwnd
		b.mu.Unlock()
		if hwnd != 0 {
			procShowWindowDnd.Call(hwnd, swHideDnd)
		}
	})
}
