package cli

import "strings"

// qrText draws a QR code (rows of '1' dark, '0' light) with two module rows per text line. It sets its own
// colours (black on white) so the code reads the same on a dark or a light terminal, and adds a quiet zone.
func qrText(rows []string) string {
	if len(rows) == 0 {
		return ""
	}
	const quiet = 2
	w := len(rows[0]) + 2*quiet
	dark := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		return y >= 0 && y < len(rows) && x >= 0 && x < len(rows[y]) && rows[y][x] == '1'
	}
	var b strings.Builder
	for y := 0; y < len(rows)+2*quiet; y += 2 {
		b.WriteString("\x1b[30;47m")
		for x := 0; x < w; x++ {
			switch top, bot := dark(x, y), dark(x, y+1); {
			case top && bot:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bot:
				b.WriteString("▄")
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String()
}
