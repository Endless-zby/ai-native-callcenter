// SPDX-License-Identifier: Apache-2.0

// Package alertprompts keeps the upgrade-alert switch's prompts on local disk.
// The alert switch must play them while PostgreSQL is unavailable, so this
// package deliberately has no database dependency.
package alertprompts

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultKey is the fallback prompt.
	DefaultKey = "default"
	// MaxAudioBytes bounds one uploaded prompt after base64 decoding.
	MaxAudioBytes = 16 << 20
)

var (
	ErrNotFound   = errors.New("alert prompt not found")
	ErrValidation = errors.New("invalid alert prompt")
)

type Prompt struct {
	Key          string
	FileName     string
	SizeBytes    int64
	UpdatedAt    time.Time
	SampleRateHz int
	Channels     int
	IsValid      bool
}

type Store struct {
	dir string
}

func New(dir string) *Store {
	if strings.TrimSpace(dir) == "" {
		dir = "/var/lib/aicc/alert-prompts"
	}
	return &Store{dir: dir}
}

func (s *Store) Dir() string { return s.dir }

// ValidKey accepts the default fallback or a dialled number. It never accepts
// a path separator, so a web key cannot escape the prompt directory.
func ValidKey(key string) bool {
	if key == DefaultKey {
		return true
	}
	if key == "" || len(key) > 20 {
		return false
	}
	for _, r := range key {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *Store) path(key string) (string, error) {
	if !ValidKey(key) {
		return "", fmt.Errorf("%w: key must be digits or default", ErrValidation)
	}
	return filepath.Join(s.dir, key+".wav"), nil
}

func (s *Store) ensure() error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("create prompt directory: %w", err)
	}
	return nil
}

func (s *Store) List() ([]Prompt, error) {
	if err := s.ensure(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	out := make([]Prompt, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".wav") {
			continue
		}
		key := strings.TrimSuffix(name, ".wav")
		if !ValidKey(key) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		p := Prompt{Key: key, FileName: name, SizeBytes: info.Size(), UpdatedAt: info.ModTime()}
		if data, err := os.ReadFile(filepath.Join(s.dir, name)); err == nil {
			p.SampleRateHz, p.Channels, p.IsValid = inspectWAV(data)
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key == DefaultKey {
			return true
		}
		if out[j].Key == DefaultKey {
			return false
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

func (s *Store) Save(key string, data []byte) (Prompt, error) {
	if len(data) == 0 {
		return Prompt{}, fmt.Errorf("%w: empty audio", ErrValidation)
	}
	if len(data) > MaxAudioBytes {
		return Prompt{}, fmt.Errorf("%w: audio exceeds %d bytes", ErrValidation, MaxAudioBytes)
	}
	rate, channels, ok := inspectWAV(data)
	if !ok {
		return Prompt{}, fmt.Errorf("%w: expected a mono 16-bit PCM WAV at 8, 16, or 24 kHz", ErrValidation)
	}
	path, err := s.path(key)
	if err != nil {
		return Prompt{}, err
	}
	if err := s.ensure(); err != nil {
		return Prompt{}, err
	}
	tmp, err := os.CreateTemp(s.dir, "."+key+".*.tmp")
	if err != nil {
		return Prompt{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return Prompt{}, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return Prompt{}, err
	}
	if err := tmp.Close(); err != nil {
		return Prompt{}, err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return Prompt{}, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return Prompt{}, err
	}
	return Prompt{
		Key: key, FileName: key + ".wav", SizeBytes: int64(len(data)),
		UpdatedAt: time.Now(), SampleRateHz: rate, Channels: channels, IsValid: true,
	}, nil
}

func (s *Store) Delete(key string) error {
	path, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

// DecodeBase64 is the wire form the API accepts; a prompt is small enough that
// the extra base64 layer is simpler than a multipart endpoint.
func DecodeBase64(encoded string) ([]byte, error) {
	if encoded == "" {
		return nil, fmt.Errorf("%w: audioBase64 is required", ErrValidation)
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > MaxAudioBytes+3 {
		return nil, fmt.Errorf("%w: audio exceeds %d bytes", ErrValidation, MaxAudioBytes)
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: audioBase64 is not valid base64", ErrValidation)
	}
	if len(data) > MaxAudioBytes {
		return nil, fmt.Errorf("%w: audio exceeds %d bytes", ErrValidation, MaxAudioBytes)
	}
	return data, nil
}

// inspectWAV checks the parts of the RIFF format the switch consumes and
// returns the sample rate and channel count. It accepts the three rates the
// alert switch is expected to receive; an operator can always convert before
// uploading.
func inspectWAV(data []byte) (rate, channels int, ok bool) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, 0, false
	}
	haveFmt, haveData := false, false
	for off := 12; off+8 <= len(data); {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		body := off + 8
		if size < 0 || body+size > len(data) {
			return 0, 0, false
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return 0, 0, false
			}
			format := binary.LittleEndian.Uint16(data[body : body+2])
			channels = int(binary.LittleEndian.Uint16(data[body+2 : body+4]))
			rate = int(binary.LittleEndian.Uint32(data[body+4 : body+8]))
			bits := binary.LittleEndian.Uint16(data[body+14 : body+16])
			if format != 1 || channels != 1 || bits != 16 {
				return 0, 0, false
			}
			haveFmt = true
		case "data":
			if size == 0 {
				return 0, 0, false
			}
			haveData = true
		}
		off = body + size
		if size%2 == 1 {
			off++
		}
	}
	if !haveFmt || !haveData {
		return 0, 0, false
	}
	switch rate {
	case 8000, 16000, 24000:
		return rate, channels, true
	default:
		return 0, 0, false
	}
}

// ReadBase64 is kept for callers that hold an encoded body but no request
// stream; it is otherwise the counterpart of DecodeBase64.
func ReadBase64(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, int64(base64.StdEncoding.EncodedLen(MaxAudioBytes)+4)))
	if err != nil {
		return nil, err
	}
	return DecodeBase64(string(raw))
}
