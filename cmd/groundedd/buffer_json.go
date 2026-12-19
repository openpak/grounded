package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// BufferJSON serializes raw bytes in Node.js Buffer.toJSON() format:
//
//	{"type":"Buffer","data":[83,65,86,...]}
//
// Grounded's UE4 FSharedSaveFileData and FUserMapSaveFileData expect a JSON
// array of integers (0..255), NOT Go's default base64 encoding for []byte.
type BufferJSON []byte

func (b BufferJSON) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	// Pre-allocate ~4 bytes per element plus wrapper overhead.
	buf.Grow(32 + len(b)*4)
	buf.WriteString(`{"type":"Buffer","data":[`)
	for i, v := range b {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(strconv.Itoa(int(v)))
	}
	buf.WriteString(`]}`)
	return buf.Bytes(), nil
}

func (b *BufferJSON) UnmarshalJSON(raw []byte) error {
	var env struct {
		Type string `json:"type"`
		Data []int  `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	out := make([]byte, len(env.Data))
	for i, n := range env.Data {
		if n < 0 || n > 255 {
			return fmt.Errorf("byte value out of range: %d", n)
		}
		out[i] = byte(n)
	}
	*b = out
	return nil
}

// isHeaderFile returns true for lightweight save header/screenshot files returned
// by GET /storage/headers and GET /playgrounds/search (omitting World.sav).
func isHeaderFile(name string) bool {
	low := strings.ToLower(name)
	if strings.HasSuffix(low, ".savheader") {
		return true
	}
	if strings.Contains(low, "screenshot") {
		return true
	}
	if strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".png") {
		return true
	}
	return false
}

// sanitizeBlobFilename validates a save file name from part.FormName().
// Rejects path traversal, separators, and control characters while preserving
// Grounded's exact keys (e.g. SaveGameHeaderData.savheader, World.sav,
// SaveGameScreenshot.jpg).
func sanitizeBlobFilename(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return "", false
	}
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." || strings.Contains(name, "..") {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c == 0x7f {
			return "", false
		}
	}
	clean := filepath.Base(name)
	if clean != name || clean == "." || clean == ".." {
		return "", false
	}
	return clean, true
}
