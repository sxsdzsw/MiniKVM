//go:build ignore

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

// Packs PNGs into a standard macOS .icns file (icp4..ic10).
// Args: <out.icns> <tag1>:<path1> <tag2>:<path2> ...
func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(stderr, "usage: go run gen_icns.go <out.icns> <tag>:<png> ...\n")
		os.Exit(1)
	}
	outPath := os.Args[1]
	var body bytes.Buffer
	for _, arg := range os.Args[2:] {
		if len(arg) < 6 || arg[4] != ':' {
			panic("invalid arg: " + arg)
		}
		tag := arg[:4]
		path := arg[5:]
		data, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		body.WriteString(tag)
		_ = binary.Write(&body, binary.BigEndian, uint32(8+len(data)))
		body.Write(data)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	_ = binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	if err := os.WriteFile(outPath, out.Bytes(), 0644); err != nil {
		panic(err)
	}
	fmt.Printf("Generated %s (%d bytes)\n", outPath, out.Len())
}

var stderr = os.Stderr
