// SPDX-License-Identifier: Apache-2.0

package alertprompts

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func testWAV() []byte {
	data := make([]byte, 44+4)
	copy(data[0:], "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 8000)
	binary.LittleEndian.PutUint32(data[28:], 16000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 4)
	return data
}

func TestSaveListDeleteAndFallbackKey(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.Save("default", testWAV()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("8888", testWAV()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Key != "default" || rows[1].Key != "8888" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].SampleRateHz != 8000 || rows[1].Channels != 1 || !rows[1].IsValid {
		t.Fatalf("metadata = %+v", rows[1])
	}
	if err := s.Delete("8888"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("8888"); err != ErrNotFound {
		t.Fatalf("second delete = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "default.wav")); err != nil {
		t.Fatal(err)
	}
}

func TestRejectInvalidKeyAndAudio(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Save("../escape", testWAV()); err == nil {
		t.Fatal("path key accepted")
	}
	if _, err := s.Save("8888", []byte("not a wav")); err == nil {
		t.Fatal("invalid audio accepted")
	}
}
