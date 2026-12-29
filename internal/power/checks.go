package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Hold is one thing that keeps the server on.
type Hold struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type process struct {
	pid, parent int
	comm        string
	args        []string
}

func (e *Env) processes() ([]process, error) {
	entries, err := os.ReadDir(e.Proc)
	if err != nil {
		return nil, err
	}
	var out []process
	for _, d := range entries {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(e.Proc, d.Name(), "comm"))
		if err != nil {
			continue // it ended meanwhile
		}
		line, _ := os.ReadFile(filepath.Join(e.Proc, d.Name(), "cmdline"))
		// "pid (name) state parent ...", and the name may hold anything.
		parent := 0
		if stat, err := os.ReadFile(filepath.Join(e.Proc, d.Name(), "stat")); err == nil {
			if f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:])); len(f) > 1 {
				parent, _ = strconv.Atoi(f[1])
			}
		}
		out = append(out, process{pid, parent, strings.TrimSpace(string(comm)), strings.Split(strings.TrimRight(string(line), "\x00"), "\x00")})
	}
	if len(out) == 0 {
		return nil, errors.New("no processes are listed")
	}
	return out, nil
}

func running(ps []process, comm string) bool {
	return slices.ContainsFunc(ps, func(p process) bool { return p.comm == comm })
}

// output runs a program with a limit of its own, so that one that hangs does not
// hang the check.
func (e *Env) output(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return e.Run(ctx, name, args...)
}

var checks = []struct {
	id, about string
	run       func(e *Env, ctx context.Context, ps []process) ([]string, error)
}{
	{"vm", "virtual machines", (*Env).vms},
	{"parity", "parity work", (*Env).parity},
	{"pool", "pool scrubs and balances", (*Env).pools},
	{"snapraid", "SnapRAID", (*Env).snapraid},
	{"files", "file copies", (*Env).copies},
	{"mover", "the mover", (*Env).mover},
	{"update", "updates", (*Env).updates},
	{"ssh", "SSH sign-ins", (*Env).ssh},
	{"smb", "open SMB files", (*Env).smb},
}

// Holding lists what keeps the server on now. A check that cannot be answered
// counts: not knowing is no reason to switch off.
func (e *Env) Holding(ctx context.Context, c Config) []Hold {
	out := []Hold{}
	ps, psErr := e.processes()
	for _, k := range checks {
		if !c.Waits(k.id) {
			continue
		}
		texts, err := []string(nil), psErr
		if err == nil {
			texts, err = k.run(e, ctx, ps)
		}
		if err != nil {
			texts = append(texts, fmt.Sprintf("Could not check %s (%s), so it waits. Switch this reason off if it stays so.", k.about, clean(err.Error())))
		}
		for _, t := range texts {
			out = append(out, Hold{k.id, t})
		}
	}
	if len(c.Containers) > 0 {
		names, err := []string(nil), psErr
		if err == nil && running(ps, "dockerd") {
			names, err = e.RunningContainers(ctx)
		}
		if err != nil {
			out = append(out, Hold{"containers", "Could not ask Docker which containers run, so it waits."})
		}
		for _, n := range names {
			if slices.Contains(c.Containers, n) {
				out = append(out, Hold{"containers", "The container " + clean(n) + " runs."})
			}
		}
	}
	return out
}

// RunningContainers are the names Docker gives.
func (e *Env) RunningContainers(ctx context.Context) ([]string, error) {
	out, err := e.output(ctx, "docker", "ps", "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

var guestName = regexp.MustCompile(`^guest=([^,]+)`)

func (e *Env) vms(_ context.Context, ps []process) (out []string, _ error) {
	for _, p := range ps {
		if !strings.HasPrefix(p.comm, "qemu-system") {
			continue
		}
		name := "without a name"
		for i, a := range p.args {
			if a == "-name" && i+1 < len(p.args) {
				name = p.args[i+1]
				if m := guestName.FindStringSubmatch(name); m != nil {
					name = m[1]
				}
			}
		}
		out = append(out, "The virtual machine "+clean(name)+" runs.")
	}
	return out, nil
}

// optional reads a file that is only there when the thing it tells of is.
func optional(file string) (string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

func field(text, key string) string {
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, key+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

var mdWork = regexp.MustCompile(`\b(resync|recovery|reshape|check) *=`)

func (e *Env) parity(context.Context, []process) (out []string, _ error) {
	nmd, err := optional(filepath.Join(e.Proc, "nmdstat"))
	if err != nil {
		return nil, err
	}
	// As MOS decides it: an action is named and some progress is under way.
	busy := func(k string) bool { n, err := strconv.ParseInt(field(nmd, k), 10, 64); return err == nil && n > 0 }
	if field(nmd, "mdResyncAction") != "" && (busy("mdResyncPos") || busy("mdResyncDt") || busy("mdResyncDb")) {
		out = append(out, "Parity work of the array is going on.")
	}
	md, err := optional(filepath.Join(e.Proc, "mdstat"))
	if mdWork.MatchString(md) {
		out = append(out, "A Linux RAID is being rebuilt or checked.")
	}
	return out, err
}

func (e *Env) pools(ctx context.Context, _ []process) (out []string, _ error) {
	mounts, err := os.ReadFile(filepath.Join(e.Proc, "mounts"))
	if err != nil {
		return nil, err
	}
	var errs []error
	seen := map[string]bool{}
	for _, l := range strings.Split(string(mounts), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || f[2] != "btrfs" || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		at := strings.ReplaceAll(f[1], `\040`, " ")
		name := clean(filepath.Base(at))
		scrub, err := e.output(ctx, "btrfs", "scrub", "status", at)
		if err != nil {
			errs = append(errs, fmt.Errorf("scrub of %s: %w", name, err))
		} else if regexp.MustCompile(`Status:\s+running`).MatchString(scrub) {
			out = append(out, "A scrub runs on the pool "+name+".")
		}
		// "balance status" ends with 1 while a balance runs, so its words decide.
		balance, err := e.output(ctx, "btrfs", "balance", "status", at)
		if strings.Contains(balance, "is running") {
			out = append(out, "A balance runs on the pool "+name+".")
		} else if err != nil && !strings.Contains(balance, "is paused") {
			errs = append(errs, fmt.Errorf("balance of %s: %w", name, err))
		}
		replace, err := e.output(ctx, "btrfs", "replace", "status", "-1", at)
		if err != nil {
			errs = append(errs, fmt.Errorf("replace on %s: %w", name, err))
		} else if strings.Contains(replace, "% done") && !strings.Contains(replace, "finished") && !strings.Contains(replace, "canceled") {
			out = append(out, "A disk is being replaced in the pool "+name+".")
		}
	}
	if e.Look("zpool") {
		z, err := e.output(ctx, "zpool", "status")
		if err != nil {
			errs = append(errs, fmt.Errorf("zpool status: %w", err))
		}
		if strings.Contains(z, "scrub in progress") {
			out = append(out, "A ZFS scrub is going on.")
		}
		if strings.Contains(z, "resilver in progress") {
			out = append(out, "A ZFS resilver is going on.")
		}
	}
	return out, errors.Join(errs...)
}

func (e *Env) snapraid(_ context.Context, ps []process) ([]string, error) {
	socks, err := filepath.Glob(filepath.Join(e.SnapRaid, "*.socket"))
	if len(socks) > 0 || running(ps, "snapraid") {
		return []string{"SnapRAID is running."}, nil
	}
	return nil, err
}

func (e *Env) copies(_ context.Context, ps []process) (out []string, _ error) {
	// An rsync daemon waits all day. It works when it has a child, which carries
	// --daemon too; two daemons on their own ports are not each other's.
	rsync := map[int]bool{}
	for _, p := range ps {
		if p.comm == "rsync" {
			rsync[p.pid] = true
		}
	}
	if slices.ContainsFunc(ps, func(p process) bool {
		return p.comm == "rsync" && (!slices.Contains(p.args, "--daemon") || rsync[p.parent])
	}) {
		out = append(out, "Files are being copied or moved (rsync).")
	}
	if running(ps, "mos_backup") {
		out = append(out, "The Backup plugin is at work.")
	}
	return out, nil
}

func (e *Env) mover(context.Context, []process) ([]string, error) {
	f, err := os.Open(e.MoverLock)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return []string{"The mover is moving files."}, nil
	}
	return nil, err
}

var updateWork = []string{"mos-os_update", "mos-kernel_update", "mos-driver_download", "mos-update_containers",
	"mos-deploy_docker", "mos-install", "apt", "apt-get", "apt-get.orig", "dpkg"}

func (e *Env) updates(_ context.Context, ps []process) ([]string, error) {
	for _, p := range ps {
		for i, a := range p.args {
			// the program, or the script an interpreter runs
			if i < 2 && slices.Contains(updateWork, filepath.Base(a)) || a == "system:auto-update" || a == "plugins:update" {
				name := filepath.Base(a)
				return []string{"An update or installation is going on (" + clean(name) + ")."}, nil
			}
		}
	}
	return nil, nil
}

var sshSession = regexp.MustCompile(`^sshd(?:-session)?: ([^ @\[]+)@`)

func (e *Env) ssh(_ context.Context, ps []process) ([]string, error) {
	var users []string
	for _, p := range ps {
		if m := sshSession.FindStringSubmatch(p.args[0]); m != nil && !slices.Contains(users, clean(m[1])) {
			users = append(users, clean(m[1]))
		}
	}
	if len(users) == 0 {
		return nil, nil
	}
	return []string{"Somebody is signed in over SSH: " + strings.Join(users, ", ") + "."}, nil
}

func (e *Env) smb(ctx context.Context, ps []process) ([]string, error) {
	if !running(ps, "smbd") {
		return nil, nil
	}
	out, err := e.output(ctx, "smbstatus", "--locks", "--json")
	if err != nil {
		return nil, err
	}
	var s struct {
		OpenFiles map[string]struct {
			Share string `json:"service_path"`
			File  string `json:"filename"`
		} `json:"open_files"`
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return nil, fmt.Errorf("smbstatus: %w", err)
	}
	n := 0
	for _, f := range s.OpenFiles {
		if f.File == "." {
			continue // a computer that shows the share holds its folder open
		}
		if i, err := os.Stat(filepath.Join(f.Share, f.File)); err == nil && i.IsDir() {
			continue
		}
		n++
	}
	if n == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf("Files are open over SMB: %d.", n)}, nil
}
