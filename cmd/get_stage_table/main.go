// get_stage_table — dump the game's stage table out of IDLLOAD.
//
// One array at EE 0x65C28C (file 0x45D28C), 16 records of 0x10C:
//
//	+0x00  ACT id for the stage's skeleton, or -1 when it has none
//	+0x04  index — the record number, except records 11 and 12 repeat 10
//	+0x08  id list: the stage MDL, then its POM textures, -1 terminated
//	 ...   a second -1-terminated list, the stage's bin (collision/light data)
//
// Record 16 is a terminator (index 16, empty list). docs/stages.md.
//
//	go run ./cmd/get_stage_table [IDLLOAD]      > docs/stage_assets.csv
//	go run ./cmd/get_stage_table -tex [IDLLOAD] > docs/stage_textures.csv
//
// -tex writes the mdl,skel,textures schema the viewer reads (gallery.go).
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
)

const (
	eeDelta   = 0x1FF000
	tableEE   = 0x65C28C
	recSize   = 0x10C
	recCount  = 16
	listStart = 8 // bytes into the record
)

func main() {
	tex := flag.Bool("tex", false, "write the viewer's mdl,skel,textures schema instead")
	flag.Parse()
	path := "data/dongles/station/fs/IDLLOAD"
	if flag.NArg() > 0 {
		path = flag.Arg(0)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	w := func(off int) int32 { return int32(binary.LittleEndian.Uint32(data[off:])) }

	if *tex {
		fmt.Println("mdl,skel,textures")
	} else {
		fmt.Println("idx,ee,act,mdl,textures,bin")
	}
	for r := 0; r < recCount; r++ {
		base := tableEE - eeDelta + r*recSize
		act, idx := w(base), w(base+4)

		// first list: mdl then textures
		var ids []int32
		i := listStart
		for ; i < recSize; i += 4 {
			v := w(base + i)
			if v == -1 {
				break
			}
			ids = append(ids, v)
		}
		if len(ids) == 0 {
			continue // the terminator record
		}
		// second list: skip the padding, then read to the next -1
		var bin []int32
		for i += 4; i < recSize; i += 4 {
			v := w(base + i)
			if v == -1 {
				break
			}
			if v != 0 {
				bin = append(bin, v)
			}
		}
		if *tex {
			// stages have no ctrl3d skeleton index; -1 is what the viewer expects there
			fmt.Printf("%d,-1,%s\n", ids[0], join(ids[1:]))
			continue
		}
		fmt.Printf("%d,0x%X,%s,%d,%s,%s\n", idx, base+eeDelta, num(act), ids[0],
			join(ids[1:]), join(bin))
	}
}

func num(v int32) string {
	if v == -1 {
		return ""
	}
	return fmt.Sprint(v)
}

func join(v []int32) string {
	s := make([]string, len(v))
	for i, x := range v {
		s[i] = fmt.Sprint(x)
	}
	return strings.Join(s, " ")
}
