package saved

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

// The encrypted file:
//
//	magic "PGPSAVED" | version 1 | argon2id time (u32) | memory KiB (u32) | threads (u8) | salt (16) | nonce (24) | ciphertext
//
// The ciphertext is XChaCha20-Poly1305 over a JSON map of key -> password, with everything before it
// as additional data, so a changed header is detected like a changed ciphertext.
const (
	fileMagic   = "PGPSAVED"
	fileVersion = 1
	saltLen     = 16
	headerLen   = len(fileMagic) + 1 + 4 + 4 + 1 + saltLen + chacha20poly1305.NonceSizeX
)

// KDF is the Argon2id cost of new files (a file's own cost is read from its header).
type KDF struct {
	Time    uint32
	Memory  uint32 // KiB
	Threads uint8
}

// DefaultKDF follows the Argon2 RFC 9106 second recommendation with 64 MiB.
var DefaultKDF = KDF{Time: 3, Memory: 64 * 1024, Threads: 4}

var (
	// ErrWrongMaster is returned when the master password does not open the file (or the file was changed).
	ErrWrongMaster = errors.New("the master password is wrong, or the saved passwords file was changed")
	errFormat      = errors.New("the saved passwords file is not in a format pgp knows")
)

// sealed is an unlocked file: the derived key and the header it was derived with, never the master password.
type sealed struct {
	kdf  KDF
	salt []byte
	key  []byte
}

func (s *sealed) wipe() {
	for i := range s.key {
		s.key[i] = 0
	}
	s.key = nil
}

func derive(master string, salt []byte, k KDF) []byte {
	return argon2.IDKey([]byte(master), salt, k.Time, k.Memory, k.Threads, chacha20poly1305.KeySize)
}

func (s *sealed) header(nonce []byte) []byte {
	b := make([]byte, 0, headerLen)
	b = append(b, fileMagic...)
	b = append(b, fileVersion)
	b = binary.BigEndian.AppendUint32(b, s.kdf.Time)
	b = binary.BigEndian.AppendUint32(b, s.kdf.Memory)
	b = append(b, s.kdf.Threads)
	b = append(b, s.salt...)
	return append(b, nonce...)
}

// parseHeader reads a file's header; the limits keep a crafted header from asking for huge work.
func parseHeader(b []byte) (KDF, []byte, []byte, error) {
	if len(b) < headerLen+chacha20poly1305.Overhead || !bytes.HasPrefix(b, []byte(fileMagic)) {
		return KDF{}, nil, nil, errFormat
	}
	p := b[len(fileMagic):]
	if p[0] != fileVersion {
		return KDF{}, nil, nil, fmt.Errorf("the saved passwords file has version %d; this pgp reads version %d", p[0], fileVersion)
	}
	k := KDF{Time: binary.BigEndian.Uint32(p[1:5]), Memory: binary.BigEndian.Uint32(p[5:9]), Threads: p[9]}
	if k.Time < 1 || k.Time > 20 || k.Memory < 8 || k.Memory > 1<<20 || k.Threads < 1 {
		return KDF{}, nil, nil, errFormat
	}
	salt := p[10 : 10+saltLen]
	nonce := p[10+saltLen : 10+saltLen+chacha20poly1305.NonceSizeX]
	return k, salt, nonce, nil
}

// openFile decrypts path with master. A missing file is os.ErrNotExist.
func openFile(path, master string) (*sealed, map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	k, salt, nonce, err := parseHeader(b)
	if err != nil {
		return nil, nil, err
	}
	s := &sealed{kdf: k, salt: append([]byte{}, salt...), key: derive(master, salt, k)}
	aead, err := chacha20poly1305.NewX(s.key)
	if err != nil {
		return nil, nil, err
	}
	plain, err := aead.Open(nil, nonce, b[headerLen:], b[:headerLen])
	if err != nil {
		s.wipe()
		return nil, nil, ErrWrongMaster
	}
	m := map[string]string{}
	if err := json.Unmarshal(plain, &m); err != nil {
		s.wipe()
		return nil, nil, errFormat
	}
	wipeBytes(plain)
	return s, m, nil
}

// newSealed makes a key for a new file from master.
func newSealed(master string, k KDF) (*sealed, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return &sealed{kdf: k, salt: salt, key: derive(master, salt, k)}, nil
}

// write encrypts m with a new nonce and replaces path atomically, mode 0600.
func (s *sealed) write(path string, m map[string]string) error {
	plain, err := json.Marshal(m)
	if err != nil {
		return err
	}
	defer wipeBytes(plain)
	aead, err := chacha20poly1305.NewX(s.key)
	if err != nil {
		return err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	h := s.header(nonce)
	return writePrivate(path, aead.Seal(h, nonce, plain, h))
}

// writePrivate writes b to path through a temporary file in the same folder: folder 0700, file 0600.
func writePrivate(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
