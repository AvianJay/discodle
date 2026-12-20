package ime

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

const magic = "DKIME01\n"

var errDictionary = errors.New("invalid Mandarin dictionary")

type dictionary struct {
	ids     map[string]uint16 // 0 is an unfinished but valid prefix
	bases   []string
	buckets [][]byte            // all entries starting with a given base
	starts  map[uint16][]uint16 // character -> possible first bases of phrases
}

// Every packed entry has length, log frequency, syllable codes and Hanzi.
// Keep a single packed byte slice instead of 160,000 heap-allocated words.
type word []byte

func (w word) length() int      { return int(w[0]) }
func (w word) weight() int      { return int(w[1]) }
func (w word) tag(i int) uint16 { return binary.LittleEndian.Uint16(w[2+i*2:]) }
func (w word) char(i int) uint16 {
	return binary.LittleEndian.Uint16(w[2+2*(w.length()+i):])
}
func (w word) text(from int) string {
	var chars [maxSyllables]rune
	for i := from; i < w.length(); i++ {
		chars[i] = rune(w.char(i))
	}
	return string(chars[from:w.length()])
}

func load(dir string) (dictionary, error) {
	var d dictionary
	f, err := os.Open(filepath.Join(dir, "mandarin.bin"))
	if err != nil {
		return d, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 10 || info.Size() > 4<<20 {
		return d, errDictionary
	}
	data := make([]byte, info.Size())
	if _, err = io.ReadFull(f, data); err != nil {
		return d, err
	}
	return parse(data)
}

func parse(b []byte) (dictionary, error) {
	var bad dictionary
	if len(b) < 10 || string(b[:8]) != magic {
		return bad, errDictionary
	}
	n := int(binary.LittleEndian.Uint16(b[8:10]))
	if n < 1 || n > 512 {
		return bad, errDictionary
	}
	b = b[10:]
	d := dictionary{
		ids:     make(map[string]uint16, n+40),
		bases:   make([]string, n+1),
		buckets: make([][]byte, n+1),
		starts:  make(map[uint16][]uint16, 5300),
	}
	for i := 1; i <= n; i++ {
		if len(b) < 5 {
			return bad, errDictionary
		}
		keyLen, size := int(b[0]), binary.LittleEndian.Uint32(b[1:5])
		b = b[5:]
		if keyLen < 3 || keyLen > 9 || len(b) < keyLen || size > uint32(len(b)-keyLen) {
			return bad, errDictionary
		}
		key := string(b[:keyLen])
		b = b[keyLen:]
		if key <= d.bases[i-1] || !utf8.ValidString(key) {
			return bad, errDictionary
		}
		for j, c := range key {
			if c < 'ㄅ' || c > 'ㄩ' {
				return bad, errDictionary
			}
			if j > 0 {
				if _, exists := d.ids[key[:j]]; !exists {
					d.ids[key[:j]] = 0
				}
			}
		}
		d.bases[i], d.ids[key] = key, uint16(i)
		d.buckets[i] = b[:size:size]
		b = b[size:]

		// Validate every record once so hot-path matchers can scan safely.
		for w := word(d.buckets[i]); len(w) != 0; {
			width := 2 + 4*w.length()
			if w.length() < 1 || w.length() > maxSyllables || width > len(w) || int(w.tag(0)>>3) != i {
				return bad, errDictionary
			}
			for j := 0; j < w.length(); j++ {
				id, tone := w.tag(j)>>3, w.tag(j)&7
				if id == 0 || int(id) > n || tone == 0 || tone > 5 || w.char(j) < '一' || w.char(j) > 0x9fff {
					return bad, errDictionary
				}
			}
			if w.length() > 1 {
				c := w.char(0)
				bases := d.starts[c]
				if len(bases) == 0 || int(bases[len(bases)-1]) != i {
					d.starts[c] = append(bases, uint16(i))
				}
			}
			w = w[width:]
		}
	}
	if len(b) != 0 {
		return bad, errDictionary
	}
	return d, nil
}
