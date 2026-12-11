//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

// Builds a multi-resolution PNG-in-ICO file AND a Windows amd64 COFF .syso resource file
// embedding RT_ICON (3) and RT_GROUP_ICON (14) with resource ID 1 so MiniKVM.exe shows the
// custom icon in Explorer, Taskbar, Alt+Tab, and LoadImageW(hInst, 1, ...) tray icon.
func main() {
	if len(os.Args) < 4 {
		fmt.Fprintf(os.Stderr, "usage: go run gen_win_rsrc.go <out.ico> <out.syso> <png1> [png2 ...]\n")
		os.Exit(1)
	}
	icoOut := os.Args[1]
	sysoOut := os.Args[2]
	pngPaths := os.Args[3:]

	type iconImg struct {
		w, h int
		data []byte
	}
	var imgs []iconImg
	for _, p := range pngPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			panic(err)
		}
		if len(b) < 24 || string(b[:8]) != "\x89PNG\r\n\x1a\n" {
			panic("not a png: " + p)
		}
		w := int(binary.BigEndian.Uint32(b[16:20]))
		h := int(binary.BigEndian.Uint32(b[20:24]))
		imgs = append(imgs, iconImg{w: w, h: h, data: b})
	}

	// 1. Write standard .ico file
	var icoBuf bytes.Buffer
	_ = binary.Write(&icoBuf, binary.LittleEndian, uint16(0))            // reserved
	_ = binary.Write(&icoBuf, binary.LittleEndian, uint16(1))            // type=ICO
	_ = binary.Write(&icoBuf, binary.LittleEndian, uint16(len(imgs)))    // count
	offset := uint32(6 + 16*len(imgs))
	for _, im := range imgs {
		bw := byte(im.w)
		if im.w >= 256 {
			bw = 0
		}
		bh := byte(im.h)
		if im.h >= 256 {
			bh = 0
		}
		icoBuf.Write([]byte{bw, bh, 0, 0})
		_ = binary.Write(&icoBuf, binary.LittleEndian, uint16(1))             // planes
		_ = binary.Write(&icoBuf, binary.LittleEndian, uint16(32))            // bpp
		_ = binary.Write(&icoBuf, binary.LittleEndian, uint32(len(im.data)))  // size
		_ = binary.Write(&icoBuf, binary.LittleEndian, offset)                // offset
		offset += uint32(len(im.data))
	}
	for _, im := range imgs {
		icoBuf.Write(im.data)
	}
	if err := os.WriteFile(icoOut, icoBuf.Bytes(), 0644); err != nil {
		panic(err)
	}

	// 2. Build RT_GROUP_ICON payload (GRPICONDIR + GRPICONDIRENTRY[])
	var grpBuf bytes.Buffer
	_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(len(imgs)))
	for i, im := range imgs {
		bw := byte(im.w)
		if im.w >= 256 {
			bw = 0
		}
		bh := byte(im.h)
		if im.h >= 256 {
			bh = 0
		}
		grpBuf.Write([]byte{bw, bh, 0, 0})
		_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(1))
		_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(32))
		_ = binary.Write(&grpBuf, binary.LittleEndian, uint32(len(im.data)))
		_ = binary.Write(&grpBuf, binary.LittleEndian, uint16(i+1)) // icon resource ID
	}

	// 3. Assemble .rsrc section (2 types: RT_ICON=3 with N entries, RT_GROUP_ICON=14 with 1 entry)
	// Structure:
	//   RootDir (16 + 2*8 = 32)
	//   Type3Dir (16 + N*8)
	//   Type14Dir (16 + 1*8 = 24)
	//   LangDirs: N + 1 directories (each 16 + 1*8 = 24)
	//   DataEntries: N + 1 entries (each 16 bytes)
	//   Payloads: N icon PNGs + 1 group icon (each 4-byte aligned)
	n := len(imgs)
	rootDirOff := uint32(0)
	type3DirOff := rootDirOff + 16 + 2*8
	type14DirOff := type3DirOff + 16 + uint32(n)*8
	langDirsOff := type14DirOff + 16 + 8
	dataEntriesOff := langDirsOff + uint32(n+1)*24
	payloadOff := dataEntriesOff + uint32(n+1)*16

	var rsrc bytes.Buffer
	writeDir := func(numID uint16) {
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // Characteristics
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // TimeDateStamp
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0)) // MajorVersion
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0)) // MinorVersion
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0)) // NumberOfNamedEntries
		_ = binary.Write(&rsrc, binary.LittleEndian, numID)     // NumberOfIdEntries
	}
	writeEntry := func(id uint32, off uint32, isDir bool) {
		_ = binary.Write(&rsrc, binary.LittleEndian, id)
		if isDir {
			off |= 0x80000000
		}
		_ = binary.Write(&rsrc, binary.LittleEndian, off)
	}

	// Root directory: type 3 (RT_ICON) and type 14 (RT_GROUP_ICON)
	writeDir(2)
	writeEntry(3, type3DirOff, true)
	writeEntry(14, type14DirOff, true)

	// Type 3 directory (IDs 1..N)
	writeDir(uint16(n))
	for i := 0; i < n; i++ {
		writeEntry(uint32(i+1), langDirsOff+uint32(i)*24, true)
	}

	// Type 14 directory (ID 1)
	writeDir(1)
	writeEntry(1, langDirsOff+uint32(n)*24, true)

	// Language directories (0x0409 en-US)
	for i := 0; i < n+1; i++ {
		writeDir(1)
		writeEntry(0x0409, dataEntriesOff+uint32(i)*16, false)
	}

	// Compute payload offsets and write DataEntries + record relocation offsets
	var payloads [][]byte
	for _, im := range imgs {
		payloads = append(payloads, im.data)
	}
	payloads = append(payloads, grpBuf.Bytes())

	var relocOffsets []uint32
	curPayloadOff := payloadOff
	for _, p := range payloads {
		relocOffsets = append(relocOffsets, uint32(rsrc.Len())) // OffsetToData field offset in .rsrc
		_ = binary.Write(&rsrc, binary.LittleEndian, curPayloadOff)
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(len(p)))
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // CodePage
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // Reserved
		padded := (uint32(len(p)) + 3) &^ 3
		curPayloadOff += padded
	}

	// Write payloads
	for _, p := range payloads {
		rsrc.Write(p)
		for rsrc.Len()%4 != 0 {
			rsrc.WriteByte(0)
		}
	}

	rsrcBytes := rsrc.Bytes()

	// 4. Write COFF AMD64 .syso file
	var coff bytes.Buffer
	const (
		coffHdrSize = 20
		secHdrSize  = 40
	)
	rawDataOff := uint32(coffHdrSize + secHdrSize)
	relocOff := rawDataOff + uint32(len(rsrcBytes))
	symOff := relocOff + uint32(len(relocOffsets)*10)

	// COFF File Header (20 bytes)
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0x8664)) // Machine: AMD64
	_ = binary.Write(&coff, binary.LittleEndian, uint16(1))      // NumberOfSections
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))      // TimeDateStamp
	_ = binary.Write(&coff, binary.LittleEndian, symOff)         // PointerToSymbolTable
	_ = binary.Write(&coff, binary.LittleEndian, uint32(1))      // NumberOfSymbols
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))      // SizeOfOptionalHeader
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))      // Characteristics

	// Section Header ".rsrc" (40 bytes)
	coff.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))                    // VirtualSize (0 in object files)
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))                    // VirtualAddress
	_ = binary.Write(&coff, binary.LittleEndian, uint32(len(rsrcBytes)))       // SizeOfRawData
	_ = binary.Write(&coff, binary.LittleEndian, rawDataOff)                   // PointerToRawData
	_ = binary.Write(&coff, binary.LittleEndian, relocOff)                     // PointerToRelocations
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0))                    // PointerToLinenumbers
	_ = binary.Write(&coff, binary.LittleEndian, uint16(len(relocOffsets)))    // NumberOfRelocations
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0))                    // NumberOfLinenumbers
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0x40000040))           // CNT_INITIALIZED_DATA | MEM_READ

	// Section raw data
	coff.Write(rsrcBytes)

	// Relocations (IMAGE_REL_AMD64_ADDR32NB = 0x0003)
	for _, ro := range relocOffsets {
		_ = binary.Write(&coff, binary.LittleEndian, ro)
		_ = binary.Write(&coff, binary.LittleEndian, uint32(0)) // SymbolTableIndex = 0 (.rsrc)
		_ = binary.Write(&coff, binary.LittleEndian, uint16(3)) // IMAGE_REL_AMD64_ADDR32NB
	}

	// Symbol table: 1 symbol for ".rsrc" (18 bytes)
	coff.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&coff, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&coff, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(&coff, binary.LittleEndian, uint16(0)) // Type
	coff.WriteByte(3)                                       // StorageClass: IMAGE_SYM_CLASS_STATIC
	coff.WriteByte(0)                                       // NumberOfAuxSymbols

	// String table (empty: 4-byte size = 4)
	_ = binary.Write(&coff, binary.LittleEndian, uint32(4))

	if err := os.WriteFile(sysoOut, coff.Bytes(), 0644); err != nil {
		panic(err)
	}
	fmt.Printf("Generated %s (%d bytes) and %s (%d bytes)\n", icoOut, icoBuf.Len(), sysoOut, coff.Len())
}
