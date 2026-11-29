// convert_sram — unpack the game's 32 KB battery-backed SRAM to JSON and pack it back.
//
//	go run ./cmd/convert_sram unpack <sram.bin> > sram.json
//	go run ./cmd/convert_sram pack <sram.json> <sram.bin>
//	go run ./cmd/convert_sram check <sram.bin>
//	go run ./cmd/convert_sram defaults [IDLLOAD] > sram.json   # factory reset, ready to edit
//
// The game keeps one 852-byte (0x354) block at offset 0, a copy of its settings struct
// (EE 0x5d3f40; load FUN_0036d6c8, save FUN_0036d778). The rest of the 32 KB is unused.
// A bad CRC or title makes the game reset everything to defaults. docs/sram.md has the
// layout and where each field was read from.
//
// unpack writes the decoded fields plus every byte as hex in "raw". pack starts from
// "raw", writes the decoded fields over it and recomputes the CRC, so edit either; a
// decoded field wins over its raw bytes.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"log"
	"os"
	"strings"
	"time"

	"github.com/Keropon/akemasu-tools/internal/cli"
	"golang.org/x/text/encoding/japanese"
)

const block = 0x354

type field struct {
	Name string
	Off  int
	Size int // 1, 2 or 4 bytes, little-endian unsigned
}

var settings = []field{
	{"volume_game", 0x38, 2},        // SOUND TEST, 0-15
	{"volume_attract", 0x3A, 2},     // 0-15
	{"output_level_bgm", 0x3C, 2},   // 0-100, steps of 10
	{"output_level_se", 0x3E, 2},    // 0-100, steps of 10
	{"output_level_voice", 0x40, 2}, // 0-100, steps of 10
	{"balance_left", 0x42, 2},       // 0-100, steps of 20
	{"balance_right", 0x44, 2},      // 0-100, steps of 20
	{"headphone_volume", 0x46, 2},   // 0-15
	{"game_cost", 0x48, 4},          // COIN OPTIONS, coins, 1-9
	{"coin_unit", 0x4C, 4},          // not on the menu: coins are divided by this for credits
	{"card_cost", 0x50, 4},          // 2-9
	{"first_play_cost", 0x54, 4},    // 5-9
	{"coin_setting_58", 0x58, 4},    // not on the menu, coin code; meaning open
	{"extra_coin_enabled", 0x5C, 4}, // 0/1: "n COIN(S) 1 EXTRA COIN"
	{"extra_coin", 0x60, 4},         // 5-9
	{"free_play", 0x64, 4},          // 0/1
	{"coin_mech_1_value", 0x68, 4},  // set to 1 by the coin reset (likely the 100-yen slot)
	{"coin_mech_2_value", 0x6C, 4},  // set to 5 (likely the 500-yen slot)
	{"group", 0x81, 1},              // network group, 0-7 = A-H
	{"network_watch", 0x83, 1},      // 0/1 (row inferred from the screen's order)
	{"location_id", 0x98, 4},        // non-zero once registered (from the network auth)
	{"language", 0xC0, 1},           // GAME OPTIONS: 0 JPN, 1 USA, 2 EUR
	{"trial_mode", 0xC2, 1},         // GAME OPTIONS: 0/1
	{"operation_mode", 0xC4, 1},     // GAME MODE: 0 online, 1 offline
	{"seconds_since_save", 0xD0, 4}, // autosave past 600; 0 after every save
	{"card_rw_uses", 0x100, 4},      // since the last CARD R/W CLEANING; 100+ asks for one
	{"card_backup_kind", 0x350, 4},  // 0 none, 1 both cards, 2/3/5 producer, 4 idol
}

var bookkeeping = func() []field {
	f := []field{
		{"power_on_time_s", 0xC8, 4},
		{"total_play_time_s", 0xCC, 4},
		{"total_play_count", 0xD4, 4},
		{"counter_d8", 0xD8, 4}, // only ever reset; unused
		{"total_100_coin", 0xDC, 4},
		{"total_500_coin_x5", 0xE0, 4}, // the screen shows this / 5
		{"total_service_a", 0xE4, 4},   // TOTAL SERVICE = a + b
		{"total_service_b", 0xE8, 4},
		{"p_card_pay_out", 0xEC, 4},
		{"u_card_pay_out", 0xF0, 4},
		{"p_card_update", 0xF4, 4},
		{"restore_count", 0xF8, 4},
		{"trial_play_count", 0xFC, 4},
		{"music_week_2nd_total", 0x188, 4}, // AVE. 2ND MUSIC WEEK = total / count
		{"music_week_2nd_count", 0x18C, 4},
		{"music_week_3rd_total", 0x190, 4},
		{"music_week_3rd_count", 0x194, 4},
		{"communication_perfect", 0x260, 4},
		{"communication_good", 0x264, 4},
		{"communication_normal", 0x268, 4},
		{"communication_bad", 0x26C, 4},
	}
	ranks := []string{"f", "e", "d", "c", "b", "a", "s"}
	for i, r := range ranks {
		f = append(f, field{"ed_player_rank_" + r, 0x150 + 4*i, 4}, field{"ed_week_total_rank_" + r, 0x16C + 4*i, 4})
	}
	for i, r := range ranks {
		f = append(f, field{"audition_play_rank_" + r, 0x270 + 4*i, 4}, field{"audition_success_rank_" + r, 0x28C + 4*i, 4})
	}
	for i, idol := range []string{"haruka", "iori", "yayoi", "azusa", "chihaya", "yukiho", "ritsuko", "makoto", "ami_mami"} {
		f = append(f, field{"idol_count_" + idol, 0x104 + 4*i, 4}) // greet.cpp, once per play
	}
	for i, song := range []string{"taiyo_no_jealousy", "here_we_go", "ohayo_asagohan", "9_02pm", "aoitori", "first_stage", "maho_wo_kakete", "agent_yoru_wo_iku", "positive", "the_idolmaster"} {
		f = append(f, field{"song_count_" + song, 0x128 + 4*i, 4}) // soto/popular.cpp
	}
	for p, lesson := range []string{"hyogen", "words", "dance", "pose", "voice"} {
		for i, r := range []string{"bad", "rank_e", "rank_d", "rank_c", "rank_b", "rank_a"} {
			f = append(f, field{"lesson_" + lesson + "_" + r, 0x198 + 0x18*p + 4*i, 4})
		}
		for i, l := range []string{"perfect", "good", "normal", "bad"} {
			f = append(f, field{"lesson_" + lesson + "_level_" + l, 0x210 + 0x10*p + 4*i, 4})
		}
	}
	return f
}()

// strings: Shift-JIS in the file, UTF-8 in the JSON
var texts = []field{{"shop_name", 0x9C, 24}, {"area_name", 0xB4, 8}}

// addresses: four bytes in memory order
var addrs = []field{
	{"ip_address", 0x84, 4},
	{"netmask", 0x88, 4},
	{"dns_primary", 0x8C, 4},   // probably
	{"dns_secondary", 0x90, 4}, // probably
	{"gateway", 0x94, 4},       // probably
}

type closeTime struct {
	PerWeekday uint32    `json:"per_weekday"` // 0: "daily" for every day
	Daily      string    `json:"daily"`       // HH:MM; before 05:00 counts as after midnight
	Weekday    [7]string `json:"weekday"`     // 0 = probably Sunday
}

type cardBackup struct {
	Time     string `json:"time"`     // when the game saved it
	Producer string `json:"producer"` // one 69-byte card track, hex
	Idol     string `json:"idol"`
}

type sram struct {
	CRC         string            `json:"crc"`
	CRCOK       bool              `json:"crc_ok"`
	Title       string            `json:"title"`
	Build       string            `json:"build"`
	Settings    map[string]uint32 `json:"settings"`
	Close       closeTime         `json:"close_time"`
	Network     map[string]string `json:"network"`
	Location    map[string]string `json:"location"`
	Bookkeeping map[string]uint32 `json:"bookkeeping"`
	CardBackup  cardBackup        `json:"card_backup"`
	Raw         []string          `json:"raw"` // the whole file, 32 bytes of hex per line
}

func get(b []byte, f field) uint32 {
	switch f.Size {
	case 1:
		return uint32(b[f.Off])
	case 2:
		return uint32(binary.LittleEndian.Uint16(b[f.Off:]))
	}
	return binary.LittleEndian.Uint32(b[f.Off:])
}

func put(b []byte, f field, v uint32) {
	if f.Size < 4 && v >= 1<<(8*f.Size) {
		log.Fatalf("%s: %d does not fit in %d byte(s)", f.Name, v, f.Size)
	}
	switch f.Size {
	case 1:
		b[f.Off] = byte(v)
	case 2:
		binary.LittleEndian.PutUint16(b[f.Off:], uint16(v))
	default:
		binary.LittleEndian.PutUint32(b[f.Off:], v)
	}
}

func bcd(v byte) int { return int(v>>4)*10 + int(v&15) }

func tobcd(n int) byte { return byte(n/10<<4 | n%10) }

func hhmm(b []byte) string { return fmt.Sprintf("%02x:%02x", b[0], b[1]) }

func putHHMM(b []byte, s, name string) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
		log.Fatalf("%s: %q is not HH:MM", name, s)
	}
	b[0], b[1] = tobcd(h), tobcd(m)
}

func crc(b []byte) uint32 {
	d := append([]byte(nil), b[:block]...)
	copy(d, []byte{0, 0, 0, 0})
	return crc32.ChecksumIEEE(d)
}

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

func read(p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		log.Fatal(err)
	}
	if len(b) < block {
		log.Fatalf("%s: %d bytes, want at least %d", p, len(b), block)
	}
	return b
}

func unpack(b []byte) sram {
	s := sram{CRC: fmt.Sprintf("%08x", binary.LittleEndian.Uint32(b)), CRCOK: binary.LittleEndian.Uint32(b) == crc(b),
		Title: cstr(b[4:0x14]), Build: cstr(b[0x14:0x1C]) + " " + cstr(b[0x1D:0x24]),
		Settings: map[string]uint32{}, Bookkeeping: map[string]uint32{}, Network: map[string]string{}, Location: map[string]string{}}
	for _, f := range settings {
		s.Settings[f.Name] = get(b, f)
	}
	for _, f := range bookkeeping {
		s.Bookkeeping[f.Name] = get(b, f)
	}
	for _, f := range addrs {
		a := b[f.Off:]
		s.Network[f.Name] = fmt.Sprintf("%d.%d.%d.%d", a[0], a[1], a[2], a[3])
	}
	for _, f := range texts {
		t, _ := japanese.ShiftJIS.NewDecoder().Bytes([]byte(cstr(b[f.Off : f.Off+f.Size])))
		s.Location[f.Name] = string(t)
	}
	s.Close.PerWeekday = uint32(b[0x70])
	s.Close.Daily = hhmm(b[0x71:])
	for d := range s.Close.Weekday {
		s.Close.Weekday[d] = hhmm(b[0x73+2*d:])
	}
	t := b[0x2A8:]
	s.CardBackup = cardBackup{
		Time:     fmt.Sprintf("20%02d-%02d-%02d %02d:%02d:%02d", bcd(t[7]), bcd(t[6]), bcd(t[5]), bcd(t[3]), bcd(t[2]), bcd(t[1])),
		Producer: hex.EncodeToString(b[0x2B0 : 0x2B0+69]),
		Idol:     hex.EncodeToString(b[0x300 : 0x300+69]),
	}
	for i := 0; i < len(b); i += 32 {
		s.Raw = append(s.Raw, hex.EncodeToString(b[i:min(i+32, len(b))]))
	}
	return s
}

func pack(s sram) []byte {
	b, err := hex.DecodeString(strings.Join(s.Raw, ""))
	if err != nil || len(b) < block {
		log.Fatalf("raw: want at least %d bytes of hex", block)
	}
	for _, set := range []struct {
		fs []field
		v  map[string]uint32
	}{{settings, s.Settings}, {bookkeeping, s.Bookkeeping}} {
		for _, f := range set.fs {
			if v, ok := set.v[f.Name]; ok {
				put(b, f, v)
			}
		}
	}
	for _, f := range addrs {
		if v, ok := s.Network[f.Name]; ok {
			var a [4]byte
			if _, err := fmt.Sscanf(v, "%d.%d.%d.%d", &a[0], &a[1], &a[2], &a[3]); err != nil {
				log.Fatalf("%s: %q is not an address", f.Name, v)
			}
			copy(b[f.Off:], a[:])
		}
	}
	for _, f := range texts {
		if v, ok := s.Location[f.Name]; ok {
			t, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte(v))
			if err != nil || len(t) > f.Size {
				log.Fatalf("%s: %q does not fit in %d bytes of Shift-JIS", f.Name, v, f.Size)
			}
			clear(b[f.Off : f.Off+f.Size])
			copy(b[f.Off:], t)
		}
	}
	if s.Close.Daily != "" {
		b[0x70] = byte(s.Close.PerWeekday)
		putHHMM(b[0x71:], s.Close.Daily, "close_time.daily")
		for d, v := range s.Close.Weekday {
			putHHMM(b[0x73+2*d:], v, "close_time.weekday")
		}
	}
	if c := s.CardBackup; c.Time != "" {
		var y, mo, d, h, mi, se int
		if _, err := fmt.Sscanf(c.Time, "%d-%d-%d %d:%d:%d", &y, &mo, &d, &h, &mi, &se); err != nil {
			log.Fatalf("card_backup.time: %q is not YYYY-MM-DD hh:mm:ss", c.Time)
		}
		t := b[0x2A8:]
		t[1], t[2], t[3], t[5], t[6], t[7] = tobcd(se), tobcd(mi), tobcd(h), tobcd(d), tobcd(mo), tobcd(y%100)
		for _, tr := range []struct {
			hex string
			off int
		}{{c.Producer, 0x2B0}, {c.Idol, 0x300}} {
			v, err := hex.DecodeString(tr.hex)
			if err != nil || len(v) != 69 {
				log.Fatal("card_backup: a card track is 69 bytes of hex")
			}
			copy(b[tr.off:], v)
		}
	}
	binary.LittleEndian.PutUint32(b, crc(b))
	return b
}

// defaults builds the SRAM the game writes after BACKUP MEMORY INITIALIZE (FUN_002cf528)
// from IDLLOAD: the title, the build stamp FUN_002cf280 makes from the compiler's
// __DATE__ and __TIME__ ("YYYYMMDD", weekday with 0 = Sunday, "hhmmss"), the settings
// table at 0x5d3e20, and zeros for the counters and the card backup.
func defaults(elfPath string) []byte {
	img, err := os.ReadFile(elfPath)
	if err != nil {
		log.Fatal(err)
	}
	at := func(va, n int) []byte { // IDLLOAD's data segment: vaddr = file offset + 0x1ff000
		o := va - 0x1ff000
		if o < 0 || o+n > len(img) {
			log.Fatalf("%s: not the Station IDLLOAD this layout was read from", elfPath)
		}
		return img[o : o+n]
	}
	if t := cstr(at(0x5d3e00, 16)); t != "THE IDOLM@STER" {
		log.Fatalf("%s: no title at 0x5d3e00 (got %q)", elfPath, t)
	}
	date, clock := cstr(at(0x5d3ec8, 12)), cstr(at(0x5d3ed8, 9))
	d, err := time.Parse("Jan _2 2006 15:04:05", date+" "+clock)
	if err != nil {
		log.Fatalf("build date %q %q: %v", date, clock, err)
	}
	b := make([]byte, 0x8000)
	copy(b[4:], at(0x5d3e00, 16))
	copy(b[0x14:], d.Format("20060102"))
	b[0x1C] = byte(d.Weekday())
	copy(b[0x1D:], d.Format("150405"))
	copy(b[0x24:], at(0x5d3e20, 0xA4))
	binary.LittleEndian.PutUint32(b, crc(b))
	return b
}

func printJSON(s sram) {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	e.Encode(s)
}

func main() {
	cli.Usage(1, "usage: convert_sram unpack <sram.bin> > sram.json\n       convert_sram pack <sram.json> <sram.bin>\n       convert_sram check <sram.bin>\n       convert_sram defaults [IDLLOAD] > sram.json   (factory reset, ready to edit and pack)")
	switch os.Args[1] {
	case "defaults":
		p := "data/dongles/station/fs/IDLLOAD"
		if len(os.Args) > 2 {
			p = os.Args[2]
		}
		printJSON(unpack(defaults(p)))
	case "check":
		cli.Usage(2, "usage: convert_sram check <sram.bin>")
		b := read(os.Args[2])
		if want, got := binary.LittleEndian.Uint32(b), crc(b); want != got {
			log.Fatalf("CRC %08x, stored %08x: the game would reset to defaults", got, want)
		}
		if t := cstr(b[4:0x14]); t != "THE IDOLM@STER" {
			log.Fatalf("title %q: the game would reset to defaults", t)
		}
		fmt.Printf("ok: CRC %08x, build %s %s\n", crc(b), cstr(b[0x14:0x1C]), cstr(b[0x1D:0x24]))
	case "unpack":
		cli.Usage(2, "usage: convert_sram unpack <sram.bin> > sram.json")
		printJSON(unpack(read(os.Args[2])))
	case "pack":
		cli.Usage(3, "usage: convert_sram pack <sram.json> <sram.bin>")
		j, err := os.ReadFile(os.Args[2])
		if err != nil {
			log.Fatal(err)
		}
		var s sram
		if err := json.Unmarshal(j, &s); err != nil {
			log.Fatal(err)
		}
		b := pack(s)
		if err := os.WriteFile(os.Args[3], b, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("wrote %s (%d bytes, CRC %08x)\n", os.Args[3], len(b), crc(b))
	default:
		log.Fatalf("unknown command %q (unpack, pack, check)", os.Args[1])
	}
}
