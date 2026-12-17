// Package accept remembers which sandbox files the user accepted
// (SPEC 4.1): a set of (file path, hash) pairs kept in the state directory.
//
// Only a request from the user's side of the API adds a pair (threat model
// invariant I10). Nothing a guest sends reaches this package.
package accept

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/outback-yak/groundstop/internal/store"
)

// perPath is how many accepted hashes are remembered for one file.
const perPath = 16

type entry struct {
	Hash string `json:"hash"`
	At   string `json:"at"`
}

type fileFormat struct {
	V        int                `json:"v"`
	Accepted map[string][]entry `json:"accepted"`
}

// Store is the acceptance record of one state directory.
type Store struct {
	mu   sync.Mutex
	path string
}

// Open returns the store kept in the file at path. The file is created on
// the first Remember.
func Open(path string) *Store { return &Store{path: path} }

func (s *Store) load() (fileFormat, error) {
	ff := fileFormat{V: 1, Accepted: map[string][]entry{}}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return ff, nil
	}
	if err != nil {
		return ff, err
	}
	if err := json.Unmarshal(b, &ff); err != nil {
		return ff, err
	}
	if ff.Accepted == nil {
		ff.Accepted = map[string][]entry{}
	}
	return ff, nil
}

// Accepted reports whether the user accepted this hash for this file path.
func (s *Store) Accepted(filePath, hash string) (bool, error) {
	if filePath == "" || hash == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ff, err := s.load()
	if err != nil {
		return false, err
	}
	for _, e := range ff.Accepted[filePath] {
		if e.Hash == hash {
			return true, nil
		}
	}
	return false, nil
}

// Remember records that the user accepted this hash for this file path.
func (s *Store) Remember(filePath, hash string) error {
	if filePath == "" || hash == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ff, err := s.load()
	if err != nil {
		return err
	}
	list := ff.Accepted[filePath]
	for _, e := range list {
		if e.Hash == hash {
			return nil
		}
	}
	list = append(list, entry{Hash: hash, At: store.FormatTime(time.Now())})
	if len(list) > perPath {
		list = list[len(list)-perPath:]
	}
	ff.Accepted[filePath] = list
	return store.WriteJSON(s.path, ff)
}
