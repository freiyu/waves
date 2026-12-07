package api

import (
	"fmt"
	"strings"

	"rsc.io/qr"
)

// qrRows encodes text as a QR code: one string per row, '1' for a dark module. The caller adds the quiet zone.
func qrRows(text string) ([]string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, fmt.Errorf("encode QR code: %w", err)
	}
	rows := make([]string, c.Size)
	for y := range rows {
		var b strings.Builder
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[y] = b.String()
	}
	return rows, nil
}
