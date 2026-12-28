package core

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
)

// What is what a program's command is now, next to what relup recorded.
type What int

// The answers.
const (
	AsInstalled   What = iota // what relup put there
	Gone                      // nothing, or only what started the program
	UpdatedItself             // the program, with another file than relup's
	SomethingElse             // not the program: a link relup didn't make, or a file in place of one it did
	OtherName                 // the settings give the command another name than it has
)

// Now is what LookAt found.
type Now struct {
	What What
	// SHA256 is the digest of a single file that updated itself.
	SHA256 string
}

// LookAt compares the command of the program p with st, its record, before
// it's shown or replaced (GO-PLAN.md §3.5). Whether the program changed its own
// file or the user did can't be told: both are UpdatedItself. A package is
// always AsInstalled: the package database knows about it.
func LookAt(ctx context.Context, d store.Dirs, p store.Program, st store.ProgramState) (Now, error) {
	if st.Command == "" {
		return Now{}, nil
	}
	if filepath.Base(st.Command) != p.CommandName() {
		return Now{What: OtherName}, nil
	}
	ours, err := install.Places{Bin: d.Bin, Apps: d.Apps()}.Ours(st.Command, st.Folder.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Now{What: Gone}, nil
	}
	if err != nil {
		return Now{}, err
	}
	if !ours {
		return Now{What: SomethingElse}, nil
	}
	was := st.ProgramSHA256
	if was == "" && KindOfFile(st.File) != Archive {
		was = st.SHA256
	}
	program := programFile(st)
	if _, err := os.Stat(program); errors.Is(err, fs.ErrNotExist) {
		return Now{What: Gone}, nil
	}
	if was == "" { // a record of 0.5.0-alpha.1's
		changed, err := install.Changed(st.Folder)
		if changed {
			return Now{What: UpdatedItself}, err
		}
		return Now{}, err
	}
	sum, err := sha256File(ctx, program)
	switch {
	case err == nil && sum == was:
		return Now{}, nil
	case err != nil:
		return Now{}, err
	case st.Folder.Path != "": // GitHub has no digest of a program in an archive
		sum = ""
	}
	return Now{What: UpdatedItself, SHA256: sum}, nil
}

// programFile returns the path of the program itself: its command may only
// start it.
func programFile(st store.ProgramState) string {
	if st.Folder.Path == "" {
		return st.Command
	}
	return filepath.Join(st.Folder.Path, filepath.FromSlash(st.Folder.Program))
}

// Shown returns st as it's to be shown: the version relup installed isn't the
// one of a program that updated itself. CheckProgram looks for that one.
func (n Now) Shown(st store.ProgramState) store.ProgramState {
	if n.What == UpdatedItself {
		st.Version, st.SHA256 = "", n.SHA256
	}
	return st
}

// NameRecords makes the records of 0.5.0-alpha.1's say which programs they
// are of, by the names in c, and returns the records.
func NameRecords(l *store.Lock, d store.Dirs, c store.Config, s store.State) (store.State, error) {
	missing := false
	for _, p := range c.Programs {
		st, ok := s.Program(p)
		missing = missing || ok && st.RepoID == 0
	}
	if !missing {
		return s, nil
	}
	err := l.UpdateState(d, func(now *store.State) error {
		for _, p := range c.Programs {
			if st, ok := now.Program(p); ok && st.RepoID == 0 {
				st.RepoID, st.Product = p.RepoID, p.Product
				now.SetProgram(st)
			}
		}
		s = *now
		return nil
	})
	return s, err
}

// ForgetOther removes a record that has the name of the new program p and is
// of another program, or doesn't say of which.
func ForgetOther(l *store.Lock, d store.Dirs, p store.Program) error {
	s, _, err := store.LoadState(d)
	if err != nil {
		return err
	}
	if st, ok := s.Program(p); ok && st.RepoID != 0 {
		return nil
	}
	return forgetRecord(l, d, p.Name)
}
