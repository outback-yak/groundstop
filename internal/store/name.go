package store

import (
	"path/filepath"
)

// NameFile holds a sandbox's name when it did not come from the sandbox
// file (SPEC 8.1). The daemon writes it; spec.json keeps the sandbox file
// as the sandbox was started with it.
const NameFile = "name.json"

// Where a sandbox's name came from (SPEC 8.1).
const (
	// NameFromFile is the sandbox file's own name.
	NameFromFile = "file"
	// NameFromUser is a name the user gave by renaming the sandbox.
	NameFromUser = "user"
	// NameFromGenerated is a short title the sandbox's own model made of
	// the task or of the user's first message.
	NameFromGenerated = "generated"
	// NameFromDefault is made without a model: the first words of the task
	// or of the user's first message, or the project folder's name.
	NameFromDefault = "default"
)

// What a default name was made of.
const (
	BasisTask    = "task"
	BasisMessage = "message"
	BasisFolder  = "folder"
)

// Name is the content of name.json.
type Name struct {
	V      int    `json:"v"`
	Name   string `json:"name"`
	Source string `json:"source"`
	// Basis is what a default or generated name was made of: the task, the
	// user's first message, or the folder. A name made of the folder waits
	// for the first message; the others are final until the user renames
	// the sandbox.
	Basis string `json:"basis,omitempty"`
	Set   string `json:"set"`
}

// ReadName reads name.json. A sandbox without one is named by its sandbox
// file, or was made before names had a source.
func ReadName(dir string) (Name, error) {
	var n Name
	err := readJSON(filepath.Join(dir, NameFile), &n)
	return n, err
}

// WriteName writes name.json.
func WriteName(dir string, n Name) error {
	return WriteJSON(filepath.Join(dir, NameFile), n)
}
