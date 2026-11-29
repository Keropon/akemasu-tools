// get_commu_graph — parse THE IDOLM@STER (NM00022) commu `.script` bytecode with
// the grammar verified against the game's interpreter (TextTask,
// FUN_0041b3b8 / FUN_0041e608 / FUN_0041e140 / FUN_0041e288 / FUN_0041ddb0 in
// dongles/station/fs/IDLLOAD; see docs/commu-script-engine.md) and emit the story graph:
//
//   - per script: text lines (speaker, text, voice id), choices (options,
//     labels, points), conditional jumps (operand, comparison, argument,
//     target label), local flag writes, mood / reliance deltas, and the block
//     graph that those edges form;
//   - the selection table from the ELF: script id = T[chara][rank][text]
//     (u32 at va 0x6943A0, strides 150/15/1) plus the location strings
//     ([rank][text][chara] 0x20-byte Shift-JIS at va 0x4D1250).
//
// Usage:
//
//	get_commu_graph -scripts data/extracted/script -elf dongles/station/fs/IDLLOAD \
//	    -json docs/commu-graph.json -csv docs/commu-table.csv [-check]
//
// -check parses every script and fails on any grammar violation (unknown
// opcode word inside the reserved range, text outside a line, unterminated
// script, GOTO to a label that does not exist).
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/japanese"
)

// ---- ELF facts (dongles/station/fs/IDLLOAD, STATION build) ---------------------------------

const (
	rwFileToVA   = 0x1FF000 // RW segment: va = file offset + 0x1FF000
	tableVA      = 0x6943A0 // u32 script ids [chara 10][rank 10][text 15]
	locationVA   = 0x4D1250 // 0x20-byte SJIS [rank 6][text 14][chara 9]
	locOpening1  = 0x4D1EB0 // opening text 1 locations [chara 9]
	locOpening4  = 0x4D1FD0 // opening text 4 locations [chara 9]
	singleVA     = 0x694378 // u32 [14] single-script ids (Game_Type != 0)
	pointTableVA = 0x753A08 // s32 [4] points per option index (2,1,0,0)
	timerTableVA = 0x694328 // s32 [20] choice time limit in seconds, by count_chara
)

var idolNames = []string{"春香", "伊織", "やよい", "あずさ", "千早", "雪歩", "律子", "真", "亜美", "その他"}
var idolRomaji = []string{"haruka", "iori", "yayoi", "azusa", "chihaya", "yukiho", "ritsuko", "makoto", "ami", "common"}
var rankNames = []string{"ランクＦ", "ランクＥ", "ランクＤ", "ランクＣ", "ランクＢ", "ランクＡ", "レッスン", "オープニング", "あいさつ", "エンディング"}
var rankRomaji = []string{"rank F", "rank E", "rank D", "rank C", "rank B", "rank A", "lesson", "opening", "greeting", "ending"}
var textNames = []string{"０１", "０２", "０３", "０４", "０５", "０６", "０７", "０８", "０９", "１０", "Ｐ１", "Ｐ２", "ＥＸ", "ＬＶ", "(15)"}

// ---- opcode table ----------------------------------------------------------

// Op describes one `80 xx` opcode as the interpreter handles it.
type OpInfo struct {
	Name string
	Args int // u16 big-endian arguments following the opcode word
	Desc string
}

// Verified against FUN_0041b3b8 (the opcode switch), FUN_0041e608 (line
// stepper), FUN_0041ddb0 (option reader), FUN_0041e140 (condition operand),
// FUN_0041e288 (condition block scanner), FUN_0041dfe0 (event list reader).
var ops = map[int]OpInfo{
	0x00: {"END_LINE", 0, "end of text line: display it, wait, then apply a pending GOTO"},
	0x01: {"NL", 0, "line break inside the text line"},
	0x02: {"END", 0, "end of script (clears the 10 local flags, computes the result)"},
	0x03: {"CHOICE", 1, "open a choice with N options (clamped to 4); display order is shuffled"},
	0x04: {"OPT1", 0, "option 1 text follows until END_OPT; a GOTO inside gives its target (2 points)"},
	0x05: {"OPT2", 0, "option 2 (1 point)"},
	0x06: {"OPT3", 0, "option 3 (0 points)"},
	0x07: {"OPT_DEFAULT", 0, "default/timeout option marker; the game skips the following word"},
	0x08: {"END_OPT", 0, "end of option text"},
	0x09: {"GOTO", 1, "jump to LABEL n when the current line ends"},
	0x0A: {"LABEL", 1, "label n"},
	0x0B: {"LINE_LEN", 1, "override the typewriter length for the line"},
	0x0C: {"NAME_A", 0, "inline text into name list A"},
	0x0D: {"NAME_B", 0, "inline text into name list B"},
	0x0E: {"EVENT_AT", 1, "schedule event n at this character of the line"},
	0x0F: {"TEXT", 0, "text marker (no-op in the game)"},
	0x10: {"SPEAKER", 1, "speaker slot n, followed by the inline name"},
	0x11: {"VOICE_G", 1, "voice group; takes the following VOICE_N value as the line number"},
	0x12: {"VOICE_N", 1, "voice line number (consumed by VOICE_G)"},
	0x13: {"TIMER", 1, "choice time limit (frames)"},
	0x14: {"CHARA", 1, "select character slot 0-2 for the following per-character ops"},
	0x15: {"ANIM_K1", 1, "per-character action at this character (kind 1)"},
	0x16: {"ANIM_K16", 1, "per-character command (table +0x52ac)"},
	0x17: {"ANIM_K2", 1, "per-character action (kind 2)"},
	0x18: {"AUTO", 0, "set auto-advance flag (+0x21d4)"},
	0x19: {"STOP", 0, "set stop flag (+0x21d8)"},
	0x1A: {"CMD_1A", 1, "per-character command (table +0x584c)"},
	0x1C: {"FLAG_SET", 1, "local flag n = 1"},
	0x1D: {"FLAG_CLR", 1, "local flag n = 0"},
	0x1E: {"OP_FLAG", 1, "condition operand: local flag n"},
	0x1F: {"SND_A2", 1, "sound/BGM entry type A (2)"},
	0x20: {"SND_A3", 1, "sound/BGM entry type A (3)"},
	0x21: {"SND_B2", 1, "sound/BGM entry type B (2)"},
	0x22: {"SND_B3", 1, "sound/BGM entry type B (3)"},
	0x23: {"CMD_23", 1, "per-character command (table +0x5b1c)"},
	0x24: {"CMD_24", 1, "per-character command (table +0x5dec)"},
	0x25: {"CMD_25", 1, "per-character command (table +0x60c0)"},
	0x26: {"CMD_26", 1, "per-character command (table +0x6390)"},
	0x27: {"ANIM_K3", 1, "per-character action (kind 3)"},
	0x28: {"CMD_28", 1, "per-character command (table +0x557c)"},
	0x29: {"EXPRESSION", 1, "facial expression / mood animation index (copied to 0x647dd4 when shown)"},
	0x2A: {"CMD_2A", 0, "per-line flag (table +0x6ed4)"},
	0x2C: {"PRELOAD", 1, "add id to the 5-slot preload list (stage/bg ids 0x13/0x14/0x18 special)"},
	0x2D: {"MODEL1", 1, "character model slot 1: idol = n/10-1, dress = n%10-1"},
	0x2E: {"MODEL2", 1, "character model slot 2"},
	0x2F: {"MODEL3", 1, "character model slot 3"},
	0x30: {"LIST_30", 1, "add id to the 5-slot list at +0x1040"},
	0x31: {"SET_106C", 1, "+0x106c = n"},
	0x32: {"BG", 1, "background index n, applied at this character"},
	0x33: {"OP_MOOD", 0, "condition operand: mood of the current character slot"},
	0x34: {"MOOD_ADD", 1, "mood[current slot] += (signed byte) n"},
	0x35: {"OP_RELIANCE", 0, "condition operand: reliance of the current character slot"},
	0x36: {"RELIANCE_ADD", 1, "reliance[current slot] += (signed byte) n"},
	0x37: {"IF_EQ", 1, "if operand == (signed byte) n  (operand = next op: OP_MOOD/OP_RELIANCE/OP_FLAG/OP_POINT/CHARA)"},
	0x38: {"IF_GT", 1, "if operand > n"},
	0x39: {"IF_LT", 1, "if operand < n"},
	0x3A: {"NOT", 0, "invert the condition result"},
	0x3B: {"ENDIF", 0, "end of condition block"},
	0x3D: {"PART", 1, "part number (+0x7a88)"},
	0x3E: {"CMD_3E", 2, "per-character command with 2 args (table +0x22d4)"},
	0x43: {"FADE_A", 1, "+0x100/+0x108 = n"},
	0x44: {"EVENT_NEXT", 0, "advance the event list cursor"},
	0x45: {"EVENT_END", 0, "end of event list"},
	0x46: {"EVENT_DATA", 1, "event data word"},
	0x47: {"CMD_47", 1, "per-character command (table +0x6934)"},
	0x48: {"RANDOM", 0, "random number (see FUN_0041b3b8 case 0x8048)"},
	0x49: {"OP_POINT", 0, "condition operand: accumulated choice point"},
	0x4A: {"PAUSE", 1, "pause with number n"},
	0x4B: {"BRANCH_TAG", 1, "argument returned to the stepper and ignored by it (seen as 0/1/2 before the merge GOTO in rank-F scripts); tags the branch"},
	0x4C: {"VOICE_WAIT", 1, "voice wait mask (+0x290)"},
	0x4F: {"SKIP_4F", 1, "argument skipped by the readers"},
	0x50: {"FADE_B", 1, "+0x104/+0x10c = n"},
}

// ---- parsed model ----------------------------------------------------------

type Op struct {
	Off  int    `json:"off"`
	Op   int    `json:"op"`
	Name string `json:"name"`
	Args []int  `json:"args,omitempty"`
	Text string `json:"text,omitempty"` // for TEXT runs (op = -1)
}

type Line struct {
	Off        int    `json:"off"`
	Speaker    string `json:"speaker,omitempty"`
	SpeakerIdx int    `json:"speaker_idx"`
	Text       string `json:"text"`
	Voice      string `json:"voice,omitempty"` // "g/n"
	Expression int    `json:"expression,omitempty"`
	CharaSlot  int    `json:"chara_slot"`
}

type Option struct {
	Index    int    `json:"index"` // 1..3, 4 = default/timeout
	Text     string `json:"text"`
	Label    int    `json:"label"`
	Points   int    `json:"points"`
	TagLabel int    `json:"tag_label,omitempty"` // OPT_DEFAULT: the (skipped) label word
}

type Exit struct {
	Kind    string  `json:"kind"` // goto | option | cond | fallthrough | end
	Label   int     `json:"label,omitempty"`
	Option  *Option `json:"option,omitempty"`
	Cond    string  `json:"cond,omitempty"` // human readable, e.g. "mood[slot0] > 3 && flag[2] == 1"
	LineOff int     `json:"line_off,omitempty"`
}

type Effect struct {
	Off   int    `json:"off"`
	Kind  string `json:"kind"` // mood | reliance | flag_set | flag_clr
	Slot  int    `json:"slot,omitempty"`
	Delta int    `json:"delta,omitempty"`
	Flag  int    `json:"flag,omitempty"`
}

type Block struct {
	ID      string   `json:"id"` // "entry" or "L<n>"
	Label   int      `json:"label"`
	Off     int      `json:"off"`
	Lines   []Line   `json:"lines"`
	Effects []Effect `json:"effects,omitempty"`
	Exits   []Exit   `json:"exits"`
}

type Script struct {
	ID        int      `json:"id"`
	Size      int      `json:"size"`
	Models    []int    `json:"models,omitempty"` // MODEL1..3 raw values
	Idols     []string `json:"idols,omitempty"`
	Preload   []int    `json:"preload,omitempty"`
	Blocks    []Block  `json:"blocks"`
	NChoices  int      `json:"n_choices"`
	NConds    int      `json:"n_conds"`
	NLines    int      `json:"n_lines"`
	MaxPoints int      `json:"max_points"`
	Ops       []Op     `json:"ops,omitempty"`
	Problems  []string `json:"problems,omitempty"`
}

var sjisDec = japanese.ShiftJIS.NewDecoder()

func sjis(b []byte) string {
	s, err := sjisDec.Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}

func s8(v int) int { return int(int8(v)) }

// tokenize splits the byte stream into opcode tokens and text runs exactly
// the way FUN_0041e608 does: a big-endian word in [0x8000,0x8052) is an
// opcode; a word >= 0x813f is two bytes of Shift-JIS text; anything else is
// skipped (that is how opcode arguments survive when the stepper lands on
// them).
func tokenize(b []byte, withText bool) ([]Op, []string) {
	var toks []Op
	var problems []string
	var text bytes.Buffer
	textOff := -1
	flush := func() {
		if text.Len() > 0 {
			toks = append(toks, Op{Off: textOff, Op: -1, Name: "TEXT_RUN", Text: sjis(text.Bytes())})
			text.Reset()
		}
		textOff = -1
	}
	for i := 0; i+2 <= len(b); {
		w := int(b[i])<<8 | int(b[i+1])
		switch {
		case w >= 0x8000 && w < 0x8052:
			flush()
			op := w & 0xff
			info, ok := ops[op]
			if !ok {
				problems = append(problems, fmt.Sprintf("unknown opcode 0x%02x at 0x%x", op, i))
				info = OpInfo{Name: fmt.Sprintf("OP_%02X", op)}
			}
			t := Op{Off: i, Op: op, Name: info.Name}
			for k := 0; k < info.Args && i+2+2*k+2 <= len(b); k++ {
				t.Args = append(t.Args, int(b[i+2+2*k])<<8|int(b[i+3+2*k]))
			}
			toks = append(toks, t)
			i += 2 + 2*len(t.Args)
			if op == 0x02 {
				return toks, problems
			}
		case w >= 0x813f:
			if textOff < 0 {
				textOff = i
			}
			text.Write(b[i : i+2])
			i += 2
		default:
			flush()
			problems = append(problems, fmt.Sprintf("stray word 0x%04x at 0x%x", w, i))
			i += 2
		}
	}
	flush()
	problems = append(problems, "no END (80 02) opcode")
	return toks, problems
}

// build turns the token stream into blocks with exits.
func build(id int, b []byte, keepOps bool) Script {
	toks, problems := tokenize(b, true)
	sc := Script{ID: id, Size: len(b), Problems: problems}
	if keepOps {
		sc.Ops = toks
	}
	labels := map[int]bool{}
	for _, t := range toks {
		if t.Op == 0x0A && len(t.Args) > 0 {
			labels[t.Args[0]] = true
		}
	}

	cur := &Block{ID: "entry", Label: -1, Off: 0}
	var line *Line
	var pendingGoto []Exit // GOTOs seen inside the current line (applied at END_LINE)
	var inOption *Option
	var choice []Option
	var choiceActive bool
	speaker, speakerIdx, chara := "", 0, 0
	voice := ""
	expression := 0
	var condParts []string
	condOpen := false
	var curText bytes.Buffer

	closeBlock := func(fall bool, next *Block) {
		if fall {
			cur.Exits = append(cur.Exits, Exit{Kind: "fallthrough", Label: next.Label})
		}
		sc.Blocks = append(sc.Blocks, *cur)
		cur = next
	}
	endLine := func(off int) {
		if line != nil {
			line.Text = curText.String()
			cur.Lines = append(cur.Lines, *line)
			sc.NLines++
		}
		curText.Reset()
		line = nil
		if choiceActive {
			// the choice's option exits belong to this block
			for i := range choice {
				o := choice[i]
				cur.Exits = append(cur.Exits, Exit{Kind: "option", Label: o.Label, Option: &o, LineOff: off})
			}
			choiceActive = false
			choice = nil
		}
		if len(pendingGoto) > 0 {
			for _, e := range pendingGoto {
				e.LineOff = off
				cur.Exits = append(cur.Exits, e)
			}
			pendingGoto = nil
		}
	}
	ensureLine := func(off int) {
		if line == nil {
			line = &Line{Off: off, Speaker: speaker, SpeakerIdx: speakerIdx, CharaSlot: chara, Voice: voice, Expression: expression}
			voice = ""
			expression = 0
		}
	}

	for i := 0; i < len(toks); i++ {
		t := toks[i]
		a := func(k int) int {
			if k < len(t.Args) {
				return t.Args[k]
			}
			return 0
		}
		switch t.Op {
		case -1: // text run
			if inOption != nil {
				inOption.Text += t.Text
			} else {
				ensureLine(t.Off)
				curText.WriteString(t.Text)
			}
		case 0x00:
			endLine(t.Off)
		case 0x01:
			if inOption != nil {
				inOption.Text += "\n"
			} else {
				ensureLine(t.Off)
				curText.WriteString("\n")
			}
		case 0x02:
			endLine(t.Off)
			cur.Exits = append(cur.Exits, Exit{Kind: "end"})
			sc.Blocks = append(sc.Blocks, *cur)
			cur = nil
		case 0x03:
			choiceActive = true
			sc.NChoices++
			sc.MaxPoints += 2
		case 0x04, 0x05, 0x06, 0x07:
			idx := t.Op - 0x03
			pts := map[int]int{1: 2, 2: 1, 3: 0, 4: 0}[idx]
			o := Option{Index: idx, Points: pts, Label: -1}
			choice = append(choice, o)
			inOption = &choice[len(choice)-1]
		case 0x08:
			inOption = nil
		case 0x09:
			if inOption != nil {
				if inOption.Index == 4 {
					// OPT_DEFAULT: the game skips this word (op 0x07 advances past
					// it); on timeout it jumps to the label of the LAST option read
					// (+0x123c), so record that instead and keep the raw value as a tag.
					inOption.TagLabel = a(0)
					if len(choice) >= 2 {
						inOption.Label = choice[len(choice)-2].Label
					}
					break
				}
				inOption.Label = a(0)
			} else if condOpen {
				e := Exit{Kind: "cond", Label: a(0), Cond: strings.Join(condParts, " && ")}
				pendingGoto = append(pendingGoto, e)
				sc.NConds++
			} else {
				pendingGoto = append(pendingGoto, Exit{Kind: "goto", Label: a(0)})
			}
			if !labels[a(0)] {
				sc.Problems = append(sc.Problems, fmt.Sprintf("GOTO undefined label %d at 0x%x", a(0), t.Off))
			}
		case 0x0A:
			endLine(t.Off)
			nb := &Block{ID: fmt.Sprintf("L%d", a(0)), Label: a(0), Off: t.Off}
			// a GOTO right before the label still counts as the exit
			fall := len(cur.Exits) == 0 || cur.Exits[len(cur.Exits)-1].Kind == "cond" || cur.Exits[len(cur.Exits)-1].Kind == "option"
			closeBlock(fall, nb)
		case 0x10:
			speakerIdx = a(0)
			// the name is the following text run
			if i+1 < len(toks) && toks[i+1].Op == -1 {
				speaker = toks[i+1].Text
				i++
			}
		case 0x11:
			voice = fmt.Sprintf("%d/", a(0))
			if i+1 < len(toks) && toks[i+1].Op == 0x12 {
				voice += fmt.Sprintf("%d", toks[i+1].Args[0])
				i++
			}
		case 0x14:
			chara = a(0)
		case 0x29:
			expression = a(0)
		case 0x2C:
			sc.Preload = append(sc.Preload, a(0))
		case 0x2D, 0x2E, 0x2F:
			sc.Models = append(sc.Models, a(0))
			if v := a(0); v >= 11 {
				idol := v/10 - 1
				if idol >= 0 && idol < 9 {
					sc.Idols = append(sc.Idols, fmt.Sprintf("%s/dress%d", idolRomaji[idol], v%10-1))
				}
			}
		case 0x34:
			cur.Effects = append(cur.Effects, Effect{Off: t.Off, Kind: "mood", Slot: chara, Delta: s8(a(0))})
		case 0x36:
			cur.Effects = append(cur.Effects, Effect{Off: t.Off, Kind: "reliance", Slot: chara, Delta: s8(a(0))})
		case 0x1C:
			cur.Effects = append(cur.Effects, Effect{Off: t.Off, Kind: "flag_set", Flag: a(0)})
		case 0x1D:
			cur.Effects = append(cur.Effects, Effect{Off: t.Off, Kind: "flag_clr", Flag: a(0)})
		case 0x37, 0x38, 0x39:
			cmp := map[int]string{0x37: "==", 0x38: ">", 0x39: "<"}[t.Op]
			operand := "?"
			// the operand is read from the word(s) after the argument
			if i+1 < len(toks) {
				n := toks[i+1]
				switch n.Op {
				case 0x33:
					operand = fmt.Sprintf("mood[slot%d]", chara)
					i++
				case 0x35:
					operand = fmt.Sprintf("reliance[slot%d]", chara)
					i++
				case 0x1E:
					operand = fmt.Sprintf("flag[%d]", n.Args[0])
					i++
				case 0x49:
					operand = "point"
					i++
				case 0x14:
					chara = n.Args[0]
					operand = fmt.Sprintf("mood[slot%d]", chara)
					i++
					if i+1 < len(toks) && (toks[i+1].Op == 0x33 || toks[i+1].Op == 0x35) {
						i++
					}
				}
			}
			if !condOpen {
				condParts = nil
				condOpen = true
			}
			condParts = append(condParts, fmt.Sprintf("%s %s %d", operand, cmp, s8(a(0))))
		case 0x3A:
			if condOpen {
				condParts = append(condParts, "NOT")
			}
		case 0x3B:
			condOpen = false
			condParts = nil
		}
	}
	if cur != nil {
		endLine(len(b))
		cur.Exits = append(cur.Exits, Exit{Kind: "end"})
		sc.Blocks = append(sc.Blocks, *cur)
	}
	return sc
}

// ---- ELF tables -------------------------------------------------------------

type Table struct {
	Script    [10][10][15]int   `json:"script"`
	Location  map[string]string `json:"location"` // "rank,text,chara" -> name
	Single    [14]int           `json:"single"`
	Points    [4]int            `json:"points"`
	TimerSecs [20]int           `json:"timer_secs"`
}

func readTables(elf []byte) Table {
	var t Table
	off := func(va int) int { return va - rwFileToVA }
	for c := 0; c < 10; c++ {
		for r := 0; r < 10; r++ {
			for x := 0; x < 15; x++ {
				t.Script[c][r][x] = int(binary.LittleEndian.Uint32(elf[off(tableVA)+(c*150+r*15+x)*4:]))
			}
		}
	}
	t.Location = map[string]string{}
	rec := func(va int) string {
		s := elf[off(va) : off(va)+0x20]
		if i := bytes.IndexByte(s, 0); i >= 0 {
			s = s[:i]
		}
		return sjis(s)
	}
	for r := 0; r < 6; r++ {
		for x := 0; x < 14; x++ {
			for c := 0; c < 9; c++ {
				if s := rec(locationVA + r*0xfc0 + x*0x120 + c*0x20); s != "" {
					t.Location[fmt.Sprintf("%d,%d,%d", r, x, c)] = s
				}
			}
		}
	}
	for c := 0; c < 9; c++ {
		t.Location[fmt.Sprintf("7,1,%d", c)] = rec(locOpening1 + c*0x20)
		t.Location[fmt.Sprintf("7,4,%d", c)] = rec(locOpening4 + c*0x20)
	}
	for i := 0; i < 14; i++ {
		t.Single[i] = int(binary.LittleEndian.Uint32(elf[off(singleVA)+i*4:]))
	}
	for i := 0; i < 4; i++ {
		t.Points[i] = int(int32(binary.LittleEndian.Uint32(elf[off(pointTableVA)+i*4:])))
	}
	for i := 0; i < 20; i++ {
		t.TimerSecs[i] = int(int32(binary.LittleEndian.Uint32(elf[off(timerTableVA)+i*4:])))
	}
	return t
}

// ---- output ------------------------------------------------------------------

type Output struct {
	Generated string            `json:"generated"`
	Idols     []string          `json:"idols"`
	IdolsRom  []string          `json:"idols_romaji"`
	Ranks     []string          `json:"ranks"`
	RanksRom  []string          `json:"ranks_romaji"`
	Texts     []string          `json:"texts"`
	Opcodes   map[string]OpInfo `json:"opcodes"`
	Table     Table             `json:"table"`
	Scripts   map[string]Script `json:"scripts"`
}

func main() {
	scriptsDir := flag.String("scripts", "data/extracted/script", "folder with NNNN.script files")
	elfPath := flag.String("elf", "data/dongles/station/fs/IDLLOAD", "IDLLOAD ELF (for the selection tables)")
	jsonOut := flag.String("json", "", "write the graph JSON here")
	csvOut := flag.String("csv", "", "write the chara/rank/text table CSV here")
	keepOps := flag.Bool("ops", false, "include the raw op stream per script in the JSON (big)")
	check := flag.Bool("check", false, "parse everything and exit 1 on any grammar problem")
	one := flag.Int("dump", 0, "print one script's blocks as text and exit")
	flag.Parse()

	files, _ := filepath.Glob(filepath.Join(*scriptsDir, "*.script"))
	sort.Strings(files)
	if len(files) == 0 {
		fmt.Fprintln(os.Stderr, "no .script files in", *scriptsDir)
		os.Exit(2)
	}
	scripts := map[string]Script{}
	nProblems := 0
	for _, f := range files {
		id, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".script"))
		if err != nil {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		sc := build(id, b, *keepOps || *one == id)
		if *one == id {
			dump(sc)
			return
		}
		// 9293–9296 (tutorial/audition text) are another dialect this parser does not
		// cover (docs/commu-script-engine.md), so -check leaves them out.
		if len(sc.Problems) > 0 && (id < 9293 || id > 9296) {
			nProblems++
			if *check {
				fmt.Printf("%d: %s\n", id, strings.Join(sc.Problems, "; "))
			}
		}
		scripts[strconv.Itoa(id)] = sc
	}
	nLines, nChoices, nConds, nBlocks := 0, 0, 0, 0
	for _, sc := range scripts {
		nLines += sc.NLines
		nChoices += sc.NChoices
		nConds += sc.NConds
		nBlocks += len(sc.Blocks)
	}
	fmt.Printf("scripts=%d lines=%d blocks=%d choices=%d cond_jumps=%d scripts_with_problems=%d\n",
		len(scripts), nLines, nBlocks, nChoices, nConds, nProblems)
	if *check && nProblems > 0 {
		os.Exit(1)
	}

	var table Table
	elf, err := os.ReadFile(*elfPath)
	if err == nil && len(elf) > 0x500000 {
		table = readTables(elf)
	} else {
		fmt.Fprintln(os.Stderr, "warning: ELF not read, tables empty:", err)
	}

	if *csvOut != "" {
		w, err := os.Create(*csvOut)
		if err != nil {
			log.Fatal(err)
		}
		cw := csv.NewWriter(w)
		cw.Write([]string{"chara", "chara_name", "rank", "rank_name", "text", "text_name", "script_id", "location", "lines", "choices", "cond_jumps", "blocks", "max_points"})
		for c := 0; c < 10; c++ {
			for r := 0; r < 10; r++ {
				for x := 0; x < 15; x++ {
					id := table.Script[c][r][x]
					if id == 0 {
						continue
					}
					sc := scripts[strconv.Itoa(id)]
					loc := table.Location[fmt.Sprintf("%d,%d,%d", r, x, c)]
					cw.Write([]string{strconv.Itoa(c), idolRomaji[c], strconv.Itoa(r), rankRomaji[r], strconv.Itoa(x), textNames[x], strconv.Itoa(id), loc,
						strconv.Itoa(sc.NLines), strconv.Itoa(sc.NChoices), strconv.Itoa(sc.NConds), strconv.Itoa(len(sc.Blocks)), strconv.Itoa(sc.MaxPoints)})
				}
			}
		}
		cw.Flush()
		w.Close()
		fmt.Println("wrote", *csvOut)
	}
	if *jsonOut != "" {
		opsOut := map[string]OpInfo{}
		for k, v := range ops {
			opsOut[fmt.Sprintf("0x%02x", k)] = v
		}
		out := Output{Generated: "get_commu_graph", Idols: idolNames, IdolsRom: idolRomaji, Ranks: rankNames, RanksRom: rankRomaji, Texts: textNames, Opcodes: opsOut, Table: table, Scripts: scripts}
		b, err := json.Marshal(out)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(*jsonOut, b, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("wrote %s (%d bytes)\n", *jsonOut, len(b))
	}
}

func dump(sc Script) {
	fmt.Printf("# script %d (%d bytes) models=%v idols=%v choices=%d conds=%d max_points=%d\n", sc.ID, sc.Size, sc.Models, sc.Idols, sc.NChoices, sc.NConds, sc.MaxPoints)
	for _, p := range sc.Problems {
		fmt.Println("  ! ", p)
	}
	for _, blk := range sc.Blocks {
		fmt.Printf("\n== block %s @0x%x\n", blk.ID, blk.Off)
		for _, l := range blk.Lines {
			v := ""
			if l.Voice != "" {
				v = " [voice " + l.Voice + "]"
			}
			fmt.Printf("  %-6s %s%s\n", l.Speaker+":", strings.ReplaceAll(l.Text, "\n", " / "), v)
		}
		for _, e := range blk.Effects {
			fmt.Printf("  * %s slot=%d delta=%d flag=%d\n", e.Kind, e.Slot, e.Delta, e.Flag)
		}
		for _, e := range blk.Exits {
			switch e.Kind {
			case "option":
				fmt.Printf("  -> option %d (%d pts) %q => L%d\n", e.Option.Index, e.Option.Points, strings.ReplaceAll(e.Option.Text, "\n", " "), e.Label)
			case "cond":
				fmt.Printf("  -> if %s => L%d\n", e.Cond, e.Label)
			case "goto":
				fmt.Printf("  -> goto L%d\n", e.Label)
			case "fallthrough":
				fmt.Printf("  -> (fall through) L%d\n", e.Label)
			default:
				fmt.Printf("  -> %s\n", e.Kind)
			}
		}
	}
}
