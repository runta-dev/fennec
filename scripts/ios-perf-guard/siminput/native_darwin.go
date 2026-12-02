package main

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework Foundation -framework IOSurface
#include <stdlib.h>
#include "bridge.h"
*/
import "C"

import (
	"fmt"
	"image"
	"unsafe"
)

func openSimulator(developer, udid string) error {
	developerString, deviceString := C.CString(developer), C.CString(udid)
	defer C.free(unsafe.Pointer(developerString))
	defer C.free(unsafe.Pointer(deviceString))
	if status := C.simulator_open(developerString, deviceString); status != 0 {
		return fmt.Errorf("simulator open failed at stage %d", status)
	}
	return nil
}

func key(usage uint32) { C.simulator_key(C.uint(usage)) }

func presentations() uint64 { return uint64(C.simulator_presentations()) }

func captureRegion(region image.Rectangle) (*image.RGBA, error) {
	capacity := region.Dx() * region.Dy() * 4
	if region.Empty() {
		capacity = 2048 * 4096 * 4
	}
	bytes := make([]byte, capacity)
	width, height := C.int(region.Dx()), C.int(region.Dy())
	if status := C.simulator_frame((*C.uchar)(unsafe.Pointer(&bytes[0])), C.int(len(bytes)), C.int(region.Min.X), C.int(region.Min.Y), &width, &height); status != 0 {
		return nil, fmt.Errorf("frame capture failed: %d", status)
	}
	for offset := 0; offset < int(width*height)*4; offset += 4 {
		bytes[offset], bytes[offset+2] = bytes[offset+2], bytes[offset]
		bytes[offset+3] = 255
	}
	return &image.RGBA{Pix: bytes[:int(width*height)*4], Stride: int(width) * 4, Rect: image.Rect(0, 0, int(width), int(height))}, nil
}
