// Package out resolves output base directories. RAW extracted assets live
// under $IMAS_OUT (default "data/extracted"); DERIVED/converted outputs (PNG, WAV, MP3,
// OBJ, readable text) live under $IMAS_CONV (default "data/converted"). Keeping the two
// apart means "extracted/" is exactly the game's raw bytes and "converted/" is
// everything we transformed. Set IMAS_OUT/IMAS_CONV=…/original vs …/modified to
// process two HDD versions without their outputs colliding.
package out

import (
	"cmp"
	"os"
	"path/filepath"
)

// Dir returns $IMAS_OUT joined with sub (base defaults to "data/extracted") — RAW assets.
func Dir(sub ...string) string {
	base := cmp.Or(os.Getenv("IMAS_OUT"), "data/extracted")
	return filepath.Join(append([]string{base}, sub...)...)
}

// Conv returns $IMAS_CONV joined with sub (base defaults to "data/converted") — DERIVED
// outputs (png/wav/mp3/obj/utf8-text).
func Conv(sub ...string) string {
	base := cmp.Or(os.Getenv("IMAS_CONV"), "data/converted")
	return filepath.Join(append([]string{base}, sub...)...)
}
