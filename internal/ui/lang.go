package ui

import (
	"fmt"
	"sync/atomic"
)

// The interface is written in English, and the English text is the key of
// every translation. Text that comes from Discord never passes through here.
// Fixed text that is stored first and shown later, as notices and the names
// of running tasks are, is translated when it is drawn.
type catalog map[string]string

var tongue atomic.Pointer[catalog] // nil for English

func tr(s string) string {
	if words := tongue.Load(); words != nil {
		if t, ok := (*words)[s]; ok {
			return t
		}
	}
	return s
}

func trf(format string, args ...any) string { return fmt.Sprintf(tr(format), args...) }

func fmtPages(page, pages int) string { return fmt.Sprintf("%d / %d", page+1, pages) }
