package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Env is everything the program touches, so that tests can stand in for all of it.
type Env struct {
	Sys, Proc string // /sys and /proc
	RunDir    string // RAM: the plan of the coming night and the locks
	Dir       string // the plugin's folder on the stick: settings.json and state.json
	SnapRaid  string // where MOS keeps the marker of a SnapRAID run
	MoverLock string
	Localtime string
	// Run runs an outside program and gives its standard output, also when it fails.
	Run      func(ctx context.Context, name string, args ...string) (string, error)
	Look     func(name string) bool
	Now      func() time.Time
	Poweroff func() error
	Notify   func(title, message, priority string) error
}

// wall is the time by the clock alone. With the monotonic reading Go keeps beside
// it, the difference of two times would not show a clock that was set meanwhile.
func (e *Env) wall() time.Time { return e.Now().Round(0) }

func (e *Env) settings() string  { return filepath.Join(e.Dir, "settings.json") }
func (e *Env) stateFile() string { return filepath.Join(e.Dir, "state.json") }
func (e *Env) planFile() string  { return filepath.Join(e.RunDir, "plan.json") }

// location is read anew every time: MOS changes the zone while programs run.
func (e *Env) location() (*time.Location, string) {
	b, err := os.ReadFile(e.Localtime)
	if err != nil {
		return time.UTC, "UTC"
	}
	name := "local time"
	if target, err := filepath.EvalSymlinks(e.Localtime); err == nil {
		if _, after, ok := strings.Cut(target, "/zoneinfo/"); ok {
			name = after
		}
	}
	loc, err := time.LoadLocationFromTZData(name, b)
	if err != nil {
		return time.UTC, "UTC"
	}
	return loc, name
}

// uptime is how long the machine has run.
func (e *Env) uptime() (time.Duration, error) {
	b, err := os.ReadFile(filepath.Join(e.Proc, "uptime"))
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, errors.New("uptime is empty")
	}
	s, err := strconv.ParseFloat(f[0], 64)
	return time.Duration(s * float64(time.Second)), err
}

func (e *Env) bootID() string {
	b, _ := os.ReadFile(filepath.Join(e.Proc, "sys/kernel/random/boot_id"))
	return strings.TrimSpace(string(b))
}

// lock takes a file lock in the run folder; wait false gives up at once.
func (e *Env) lock(name string, wait bool) (func(), error) {
	if err := os.MkdirAll(e.RunDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(e.RunDir, name+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// readJSON reads a file of our own; none is not an error.
func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s is damaged: %w", file, err)
	}
	return nil
}

// flush puts a file or a folder on the medium; tests watch it.
var flush = (*os.File).Sync

// writeJSON replaces a file in one step, and only if it would change: the stick
// wears, and a power cut must leave the old or the new.
func writeJSON(file string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(file); err == nil && string(old) == string(b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // nothing left to remove after the rename
	_, err = f.Write(b)
	err = errors.Join(err, flush(f), f.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), file); err != nil {
		return err
	}
	// The new name is in the folder, which is flushed by itself.
	return flushPath(filepath.Dir(file))
}

// flushPath flushes a file or a folder that is there.
func flushPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(flush(f), f.Close())
}

// clean makes a name from outside (a container, a user, a machine) fit for a
// message: printable, without markup characters, and short.
func clean(s string) string {
	out := []rune{}
	for _, r := range s {
		if !unicode.IsPrint(r) || strings.ContainsRune("<>&\"'`\\", r) {
			r = '?'
		}
		if out = append(out, r); len(out) == 64 {
			break
		}
	}
	return string(out)
}
