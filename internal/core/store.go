package core

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// Store keeps one AES-256-GCM file of face vectors for each user.
type Store struct {
	dir  string
	aead cipher.AEAD
}

func NewStore(dir string, key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, errors.New("key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Store{dir, aead}, os.MkdirAll(dir, 0o700)
}

func (s *Store) path(uid uint32) string {
	return filepath.Join(s.dir, strconv.FormatUint(uint64(uid), 10)+".faces")
}

// aad ties a file to its owner, so one user's file cannot be renamed into
// another's.
func aad(uid uint32) []byte { return []byte("faceunlock:" + strconv.FormatUint(uint64(uid), 10)) }

func (s *Store) Load(uid uint32) ([]Face, error) {
	data, err := os.ReadFile(s.path(uid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.aead.Open(nil, nil, data, aad(uid))
	if err != nil {
		return nil, errors.New("face data cannot be decrypted (wrong key or changed file)")
	}
	var faces []Face
	return faces, json.Unmarshal(plain, &faces)
}

func (s *Store) Save(uid uint32, faces []Face) error {
	if len(faces) == 0 {
		err := os.Remove(s.path(uid))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	plain, err := json.Marshal(faces)
	if err != nil {
		return err
	}
	return WriteFile(s.path(uid), s.aead.Seal(nil, nil, plain, aad(uid)), 0o600)
}

func (s *Store) secretPath(uid uint32) string {
	return filepath.Join(s.dir, strconv.FormatUint(uint64(uid), 10)+".secret")
}

// secretAAD differs from aad, so a face file cannot pose as a password.
func secretAAD(uid uint32) []byte { return append(aad(uid), ":secret"...) }

// SaveSecret keeps the login password that opens the keyring. An empty one
// removes it.
func (s *Store) SaveSecret(uid uint32, secret []byte) error {
	if len(secret) == 0 {
		err := os.Remove(s.secretPath(uid))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return WriteFile(s.secretPath(uid), s.aead.Seal(nil, nil, secret, secretAAD(uid)), 0o600)
}

// Secret returns the saved password, or nil.
func (s *Store) Secret(uid uint32) ([]byte, error) {
	data, err := os.ReadFile(s.secretPath(uid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.aead.Open(nil, nil, data, secretAAD(uid))
}

// WriteFile replaces a file in one step.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
