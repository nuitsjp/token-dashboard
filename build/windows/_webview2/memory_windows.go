// Compiled into Wails' edge package by scripts/build-webview.mjs.
package edge

import (
	"log"
	"unsafe"
)

// In WebView2.h, ICoreWebView2_19 inherits IUnknown and 116 methods
// from ICoreWebView2 through ICoreWebView2_18, then the two target methods.
type memoryTargetVtbl struct {
	_IUnknownVtbl
	_                         [116]ComProc
	GetMemoryUsageTargetLevel ComProc
	PutMemoryUsageTargetLevel ComProc
}

func (e *Chromium) setWindowVisibility(visible bool) error {
	if err := e.controller.PutIsVisible(visible); err != nil {
		return err
	}
	if !e.IsReady() {
		return nil
	}
	var core *struct{ vtbl *memoryTargetVtbl }
	iid := NewGUID("{6921f954-79b0-437f-a997-c85811897c68}")
	hr, _, _ := e.webview.vtbl.QueryInterface.Call(
		uintptr(unsafe.Pointer(e.webview)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&core)))
	if hr != 0 {
		// Visibility already changed. The memory hint requires ICoreWebView2_19.
		return nil
	}
	defer core.vtbl.Release.Call(uintptr(unsafe.Pointer(core)))
	const normal, low = 0, 1
	level := uintptr(normal)
	if !visible {
		level = low
	}
	hr, _, _ = core.vtbl.PutMemoryUsageTargetLevel.Call(uintptr(unsafe.Pointer(core)), level)
	if hr != 0 {
		log.Printf("WebView2 memory target: HRESULT %#x", hr)
	}
	return nil
}
