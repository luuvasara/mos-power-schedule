package power

// The machine is made up: a folder stands in for /sys and /proc, every program
// is answered by the test, and Poweroff only counts.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

var ctx = context.Background()

type machine struct {
	t       *testing.T
	e       *Env
	root    string
	loc     *time.Location
	now     time.Time
	booted  time.Time
	offset  time.Duration // the hardware clock against the system clock
	offs    int
	offErr  error
	notes   []string
	answers map[string]func(args []string) (string, error)
	ran     []string
}

func (m *machine) file(name, content string) {
	m.t.Helper()
	p := filepath.Join(m.root, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(content), 0o644)); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) read(name string) string {
	b, err := os.ReadFile(filepath.Join(m.root, name))
	if err != nil {
		m.t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func (m *machine) proc(pid int, comm string, args ...string) {
	m.file("proc/"+strconv.Itoa(pid)+"/comm", comm+"\n")
	m.file("proc/"+strconv.Itoa(pid)+"/cmdline", strings.Join(args, "\x00")+"\x00")
}

// at moves the clocks: wall time in the zone, "2027-01-04 23:00".
func (m *machine) at(wall string) {
	m.t.Helper()
	t, err := time.ParseInLocation("2006-01-02 15:04", wall, m.loc)
	if err != nil {
		m.t.Fatal(err)
	}
	m.set(t)
}

func (m *machine) set(t time.Time) {
	m.now = t
	m.file("proc/uptime", strconv.FormatFloat(t.Sub(m.booted).Seconds(), 'f', 2, 64)+" 0\n")
	m.file("sys/class/rtc/rtc0/since_epoch", strconv.FormatInt(t.Add(m.offset).Unix(), 10)+"\n")
}

func (m *machine) boot(id string, at time.Time) {
	m.booted = at
	m.file("proc/sys/kernel/random/boot_id", id+"\n")
	if err := os.RemoveAll(m.e.RunDir); err != nil {
		m.t.Fatal(err)
	}
}

const mac = "52:54:00:00:00:01"

// Monday 4 January 2027 in Helsinki, 20:00, up since noon. Off at 23:00 every
// day, wake at 07:00.
func newMachine(t *testing.T) *machine {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	m := &machine{t: t, root: root, loc: loc, answers: map[string]func([]string) (string, error){}}
	m.e = &Env{
		Sys: root + "/sys", Proc: root + "/proc", RunDir: root + "/run", Dir: root + "/boot",
		SnapRaid: root + "/snapraid", MoverLock: root + "/mover.lock", Localtime: root + "/localtime",
		Run: func(_ context.Context, name string, args ...string) (string, error) {
			m.ran = append(m.ran, name+" "+strings.Join(args, " "))
			if f := m.answers[name]; f != nil {
				return f(args)
			}
			return "", errors.New("no answer for " + name)
		},
		Look:     func(name string) bool { return m.answers[name] != nil },
		Now:      func() time.Time { return m.now },
		Poweroff: func() error { m.offs++; return m.offErr },
		Notify:   func(_, message, priority string) error { m.notes = append(m.notes, priority+": "+message); return nil },
	}
	if err := os.Symlink("/usr/share/zoneinfo/Europe/Helsinki", m.e.Localtime); err != nil {
		t.Fatal(err)
	}
	m.file("sys/class/rtc/rtc0/wakealarm", "")
	m.file("sys/class/rtc/rtc0/device/power/wakeup", "enabled\n")
	m.proc(1, "init", "init [2]")
	m.file("proc/mounts", "tmpfs / tmpfs rw 0 0\n")
	m.boot("boot-one", time.Date(2027, 1, 4, 12, 0, 0, 0, loc))
	m.at("2027-01-04 20:00")
	m.save(m.config())
	return m
}

func (m *machine) config() Config {
	c := Defaults()
	c.Enabled, c.Days, c.WarnMinutes, c.WaitMinutes = true, map[string]Day{}, 10, 120
	for _, d := range DayIDs {
		c.Days[d] = Day{"23:00", "07:00"}
	}
	return c
}

func (m *machine) save(c Config) {
	b, err := json.Marshal(c)
	if err != nil {
		m.t.Fatal(err)
	}
	m.file("boot/settings.json", string(b))
}

func (m *machine) tick() {
	m.t.Helper()
	if err := m.e.Tick(ctx); err != nil {
		m.t.Fatal(err)
	}
}

// run ticks every minute up to the wall time.
func (m *machine) run(until string) {
	m.t.Helper()
	end, err := time.ParseInLocation("2006-01-02 15:04", until, m.loc)
	if err != nil {
		m.t.Fatal(err)
	}
	for t := m.now; !t.After(end) && m.offs == 0; t = t.Add(time.Minute) {
		m.set(t)
		m.tick()
	}
}

func (m *machine) state() state {
	s, err := m.e.state()
	if err != nil {
		m.t.Fatal(err)
	}
	return s
}

func (m *machine) alarm() int64 {
	n, err := readNumber(m.root + "/sys/class/rtc/rtc0/wakealarm")
	if err != nil {
		m.t.Fatal(err)
	}
	return n
}

func (m *machine) unix(wall string) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04", wall, m.loc)
	if err != nil {
		m.t.Fatal(err)
	}
	return t.Unix()
}

func (m *machine) said(part string) int {
	n := 0
	for _, s := range m.notes {
		if strings.Contains(s, part) {
			n++
		}
	}
	return n
}

func TestOneNight(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 22:59")
	if m.offs != 0 || m.alarm() != 0 {
		t.Fatal("acted before the time")
	}
	if m.said("switches off at 23:00") != 1 {
		t.Fatalf("one warning expected: %q", m.notes)
	}
	if _, err := os.Stat(m.root + "/boot/state.json"); err == nil {
		t.Fatal("the stick was written while nothing happened")
	}
	m.run("2027-01-04 23:00")
	if m.offs != 1 {
		t.Fatalf("switched off %d times: %v", m.offs, m.state().Events)
	}
	if m.alarm() != m.unix("2027-01-05 07:00") {
		t.Fatal("alarm", m.alarm())
	}
	s := m.state()
	if s.Last == nil || s.Last.Boot != "boot-one" || !s.Last.Woke.IsZero() {
		t.Fatalf("%+v", s.Last)
	}
	// While it shuts down, a later minute changes nothing.
	before := m.read("boot/state.json")
	m.set(m.now.Add(time.Minute))
	m.tick()
	if m.offs != 1 || m.alarm() == 0 || m.read("boot/state.json") != before {
		t.Fatal("something changed during the shutdown")
	}
	// It wakes. The record is closed once the time has had a moment to be set.
	m.boot("boot-two", time.Date(2027, 1, 5, 7, 0, 0, 0, m.loc))
	m.at("2027-01-05 07:01")
	m.tick()
	if !m.state().Last.Woke.IsZero() {
		t.Fatal("recorded before the clock had time to be set")
	}
	m.at("2027-01-05 07:04")
	m.tick()
	l := m.state().Last
	if l.Woke.Unix() != m.unix("2027-01-05 07:00") || l.Planned.Unix() != m.unix("2027-01-05 07:00") {
		t.Fatalf("%+v", l)
	}
}

func TestWarningThatWasNotTakenIsSentAgain(t *testing.T) {
	m := newMachine(t)
	take := m.e.Notify
	m.e.Notify = func(string, string, string) error { return errors.New("no socket") }
	m.run("2027-01-04 22:55")
	m.e.Notify = take
	m.run("2027-01-04 22:59")
	if n := m.said("switches off at 23:00"); n != 1 {
		t.Fatal("warned", n, "times", m.notes)
	}
}

func TestClockInLocalTime(t *testing.T) {
	m := newMachine(t)
	m.offset = 2 * time.Hour // the hardware clock shows Helsinki time
	m.set(m.now)
	m.run("2027-01-04 23:00")
	if m.alarm() != m.unix("2027-01-05 07:00")+7200 {
		t.Fatal("alarm", m.alarm()-m.unix("2027-01-05 07:00"))
	}
}

func TestEveryReason(t *testing.T) {
	// Each makes the clean machine busy in one way.
	for name, c := range map[string]struct {
		id    string
		setup func(m *machine)
		says  string
	}{
		"vm":      {"vm", func(m *machine) { m.proc(10, "qemu-system-x86", "qemu", "-name", "guest=win11,debug=on") }, "virtual machine win11 runs"},
		"parity":  {"parity", func(m *machine) { m.file("proc/nmdstat", "mdResyncAction=check P\nmdResyncPos=100\n") }, "Parity work"},
		"md raid": {"parity", func(m *machine) { m.file("proc/mdstat", "[=>...] resync = 8.0%\n") }, "Linux RAID"},
		"scrub":   {"pool", btrfs("Status:           running", "No balance found", "Never started"), "scrub runs on the pool tank"},
		"balance": {"pool", btrfs("no stats available", "Balance on '/mnt/tank' is running", "Never started"), "balance runs"},
		"replace": {"pool", btrfs("", "No balance found", "45.0% done, 0 write errs"), "being replaced"},
		"zfs": {"pool", func(m *machine) {
			m.answers["zpool"] = func([]string) (string, error) { return "  scan: resilver in progress since now", nil }
		}, "resilver"},
		"snapraid socket":  {"snapraid", func(m *machine) { m.file("snapraid/tank.socket", "") }, "SnapRAID"},
		"snapraid process": {"snapraid", func(m *machine) { m.proc(10, "snapraid", "snapraid", "sync") }, "SnapRAID"},
		"rsync":            {"files", func(m *machine) { m.proc(10, "rsync", "rsync", "-a", "/a/", "/b/") }, "rsync"},
		"rsync daemon at work": {"files", func(m *machine) {
			m.proc(10, "rsync", "rsync", "--daemon")
			m.proc(11, "rsync", "rsync", "--daemon")
			m.file("proc/11/stat", "11 (rsync) S 10 0 0\n")
		}, "rsync"},
		"backup": {"files", func(m *machine) { m.proc(10, "mos_backup", "/usr/bin/plugins/mos_backup") }, "Backup"},
		"mover": {"mover", func(m *machine) {
			m.file("mover.lock", "")
			f, err := os.Open(m.e.MoverLock)
			if err == nil {
				err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
			}
			if err != nil {
				m.t.Fatal(err)
			}
			m.t.Cleanup(func() { f.Close() })
		}, "mover"},
		"os update": {"update", func(m *machine) { m.proc(10, "bash", "/bin/bash", "/usr/local/bin/mos-os_update", "stable") }, "mos-os_update"},
		"auto update": {"update", func(m *machine) {
			m.proc(10, "node", "node", "/usr/local/bin/mos-api_cli", "system:auto-update")
		}, "update"},
		"ssh": {"ssh", func(m *machine) { m.proc(10, "sshd-session", "sshd-session: root@pts/0") }, "over SSH: root."},
		"smb": {"smb", smb(`{"open_files":{"/mnt/tank/a.mkv":{"service_path":"/mnt/tank","filename":"a.mkv"}}}`), "open over SMB: 1"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			if got := m.e.Holding(ctx, m.config()); len(got) != 0 {
				t.Fatalf("control: the clean machine is held: %v", got)
			}
			c.setup(m)
			got := m.e.Holding(ctx, m.config())
			if len(got) != 1 || got[0].ID != c.id || !strings.Contains(got[0].Text, c.says) {
				t.Fatalf("%v", got)
			}
			off := m.config()
			off.Reasons = map[string]bool{c.id: false}
			if got := m.e.Holding(ctx, off); len(got) != 0 {
				t.Fatalf("switched off and still held: %v", got)
			}
		})
	}
}

func btrfs(scrub, balance, replace string) func(*machine) {
	return func(m *machine) {
		m.file("proc/mounts", "/dev/sda /mnt/tank btrfs rw 0 0\n/dev/sda /mnt/tank/sub btrfs rw 0 0\n")
		m.answers["btrfs"] = func(a []string) (string, error) {
			switch a[0] {
			case "scrub":
				return scrub, nil
			case "balance":
				if strings.Contains(balance, "is running") {
					return balance, errors.New("exit status 1")
				}
				return balance, nil
			}
			return replace, nil
		}
	}
}

func smb(answer string) func(*machine) {
	return func(m *machine) {
		m.proc(20, "smbd", "smbd")
		m.answers["smbstatus"] = func([]string) (string, error) { return answer, nil }
	}
}

func TestQuietThingsDoNotHold(t *testing.T) {
	m := newMachine(t)
	m.proc(10, "rsync", "rsync", "--daemon")
	m.proc(11, "sshd", "sshd: /usr/sbin/sshd [listener]")
	m.proc(12, "sshd-session", "sshd-session: root [priv]")
	m.file("proc/nmdstat", "mdResyncAction=check P\nmdResyncPos=0\n")
	m.file("mover.lock", "")
	smb(`{"open_files":{"x":{"service_path":"/","filename":"."},"y":{"service_path":"/","filename":"usr"}}}`)(m)
	btrfs("Status: finished", "No balance found on '/mnt/tank'", "Started on 1.Jan, finished on 1.Jan")(m)
	if got := m.e.Holding(ctx, m.config()); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestNotKnowingHolds(t *testing.T) {
	for name, setup := range map[string]func(*machine){
		"smbstatus fails":    func(m *machine) { m.proc(20, "smbd", "smbd") },
		"smbstatus not JSON": smb("Locked files:"),
		"btrfs fails":        func(m *machine) { m.file("proc/mounts", "/dev/sda /mnt/tank btrfs rw 0 0\n") },
		"no mounts":          func(m *machine) { m.e.Proc = m.root + "/proc"; os.Remove(m.root + "/proc/mounts") },
		"no processes":       func(m *machine) { os.RemoveAll(m.root + "/proc/1") },
	} {
		m := newMachine(t)
		setup(m)
		got := m.e.Holding(ctx, m.config())
		if len(got) == 0 || !strings.Contains(got[0].Text, "Could not check") {
			t.Fatal(name, got)
		}
	}
}

func TestContainersAndUntrustedNames(t *testing.T) {
	m := newMachine(t)
	m.proc(10, "dockerd", "dockerd")
	m.proc(11, "sshd-session", "sshd-session: <img\x1b@pts/0")
	m.answers["docker"] = func([]string) (string, error) { return "plex\nother\n", nil }
	c := m.config()
	c.Containers = []string{"plex"}
	got := m.e.Holding(ctx, c)
	if len(got) != 2 || got[1].Text != "The container plex runs." {
		t.Fatal(got)
	}
	if strings.ContainsAny(got[0].Text, "<\x1b") || !strings.Contains(got[0].Text, "?img?") {
		t.Fatalf("%q", got[0].Text)
	}
	m.answers["docker"] = func([]string) (string, error) { return "", errors.New("daemon busy") }
	if got := m.e.Holding(ctx, c); !slices.ContainsFunc(got, func(h Hold) bool { return h.ID == "containers" }) {
		t.Fatal("Docker did not answer and it did not wait", got)
	}
	if clean(strings.Repeat("a", 200)) != strings.Repeat("a", 64) {
		t.Fatal("names are cut")
	}
}

func TestWaitsThenSwitchesOff(t *testing.T) {
	m := newMachine(t)
	m.proc(10, "snapraid", "snapraid")
	m.run("2027-01-04 23:30")
	if m.offs != 0 {
		t.Fatal("switched off while SnapRAID ran")
	}
	st, err := m.e.Status(ctx)
	if err != nil || st.Next.WaitingUntil.Unix() != m.unix("2027-01-05 01:00") {
		t.Fatal(st.Next, err)
	}
	os.RemoveAll(m.root + "/proc/10")
	m.run("2027-01-04 23:31")
	if m.offs != 1 {
		t.Fatal("not switched off once it was free")
	}
}

func TestGivesUp(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Config)
		until  string
		says   string
	}{
		"after the wait":  {func(c *Config) {}, "2027-01-05 01:05", "after 120 minutes"},
		"no wait":         {func(c *Config) { c.WaitMinutes = 0 }, "2027-01-04 23:00", "something was going on"},
		"wake time comes": {func(c *Config) { c.WaitMinutes = 720 }, "2027-01-05 06:56", "the wake time came"},
	} {
		m := newMachine(t)
		cfg := m.config()
		c.change(&cfg)
		m.save(cfg)
		m.proc(10, "snapraid", "snapraid")
		m.run(c.until)
		if m.offs != 0 || m.said("Stayed on: ") != 1 || m.said(c.says) != 1 {
			t.Fatal(name, m.offs, m.notes)
		}
		// It does not switch off later that night.
		os.RemoveAll(m.root + "/proc/10")
		m.run("2027-01-05 09:00")
		if m.offs != 0 {
			t.Fatal(name, "switched off after it had given up")
		}
		m.run("2027-01-05 23:00")
		if m.offs != 1 {
			t.Fatal(name, "the next night was lost too")
		}
	}
}

func TestLateCronWithNoWait(t *testing.T) {
	m := newMachine(t)
	c := m.config()
	c.WaitMinutes = 0
	m.save(c)
	m.tick()
	m.booted = m.booted.Add(0)
	m.at("2027-01-04 20:00")
	m.run("2027-01-04 22:59")
	m.at("2027-01-04 23:01")
	m.tick()
	if m.offs != 1 {
		t.Fatal("a minute late and it did nothing", m.notes)
	}
}

func TestNotTonight(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 22:00")
	if err := m.e.Skip(true); err != nil {
		t.Fatal(err)
	}
	m.run("2027-01-05 03:00")
	if m.offs != 0 {
		t.Fatal("switched off although left on")
	}
	m.run("2027-01-05 23:00")
	if m.offs != 1 || m.now.Unix() != m.unix("2027-01-05 23:00") {
		t.Fatal("the next night", m.offs, m.now)
	}
}

// While the switch-off is being prepared, one of the two looks at the reasons is
// the place to slip something in: the second for a change of mind, the first for
// work that the second has to find (the second has listed the processes already
// when it asks smbstatus).
func (m *machine) duringPreparation(look int, f func()) {
	n := 0
	m.proc(20, "smbd", "smbd")
	m.answers["smbstatus"] = func([]string) (string, error) {
		if m.now.Unix() >= m.unix("2027-01-04 23:00") {
			if n++; n == look {
				f()
			}
		}
		return `{}`, nil
	}
}

func TestChangesDuringPreparationWin(t *testing.T) {
	for name, f := range map[string]func(m *machine){
		"not tonight": func(m *machine) {
			if err := m.e.Skip(true); err != nil {
				m.t.Fatal(err)
			}
		},
		"schedule changed": func(m *machine) {
			c := m.config()
			c.Days["mon"] = Day{"23:30", "07:00"}
			m.save(c)
		},
		"switched off": func(m *machine) {
			c := m.config()
			c.Enabled = false
			m.save(c)
		},
		"wake time changed": func(m *machine) {
			c := m.config()
			c.Days["tue"] = Day{"23:00", "06:00"}
			c.Days["mon"] = Day{"23:00", "05:00"}
			m.save(c)
		},
		"something started": func(m *machine) { m.proc(10, "snapraid", "snapraid") },
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			look := 2
			if name == "something started" {
				look = 1
			}
			m.duringPreparation(look, func() { f(m) })
			m.run("2027-01-04 23:00")
			if m.offs != 0 || m.alarm() != 0 {
				t.Fatal(name, "switched off or left the alarm", m.offs, m.alarm())
			}
			if l := m.state().Last; l != nil {
				t.Fatal(name, l)
			}
			// Tonight's, not tomorrow's, is what "Not tonight" meant.
			if name == "not tonight" && m.state().Skip.Unix() != m.unix("2027-01-04 23:00") {
				t.Fatal(m.state().Skip)
			}
		})
	}
}

func TestWakeThatCannotBeSetKeepsItOn(t *testing.T) {
	for name, breakIt := range map[string]func(m *machine){
		"no clock": func(m *machine) { os.RemoveAll(m.root + "/sys/class/rtc") },
		"not kept": func(m *machine) {
			os.Remove(m.root + "/sys/class/rtc/rtc0/wakealarm")
			os.Symlink("/dev/null", m.root+"/sys/class/rtc/rtc0/wakealarm")
		},
		"cannot be read": func(m *machine) {
			os.Remove(m.root + "/sys/class/rtc/rtc0/wakealarm")
			os.Mkdir(m.root+"/sys/class/rtc/rtc0/wakealarm", 0o755)
		},
		"card not there": func(m *machine) {
			c := m.config()
			c.WakeCards = []string{mac}
			os.MkdirAll(m.root+"/sys/class/net", 0o755)
			m.save(c)
		},
	} {
		m := newMachine(t)
		breakIt(m)
		m.run("2027-01-05 01:30")
		if m.offs != 0 || m.said("The wake cannot be set") == 0 || m.said("Stayed on") != 1 {
			t.Fatal(name, m.offs, m.notes)
		}
		if n := m.said("The server stays on while that is so"); n != 1 {
			t.Fatal(name, "told", n, "times")
		}
	}
}

func TestWakeOnLanOnlyNeedsNoClock(t *testing.T) {
	m := newMachine(t)
	c := m.config()
	c.WakeClock = false
	m.save(c)
	os.RemoveAll(m.root + "/sys/class/rtc/rtc0/wakealarm")
	m.run("2027-01-04 23:00")
	if m.offs != 1 {
		t.Fatal(m.notes)
	}
}

func TestShutdownThatDoesNotStart(t *testing.T) {
	m := newMachine(t)
	m.offErr = errors.New("refused")
	m.run("2027-01-04 22:59")
	m.at("2027-01-04 23:00")
	err := m.e.Tick(ctx)
	if err == nil || m.offs != 1 || m.alarm() != 0 || m.state().Last != nil || m.said("stays on") != 1 {
		t.Fatal(err, m.offs, m.alarm(), m.state().Last, m.notes)
	}
}

func TestShutdownThatDoesNotHappen(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 23:00")
	m.at("2027-01-04 23:31")
	m.tick()
	if !m.state().Last.Failed || m.alarm() != 0 || m.said("did not") != 1 {
		t.Fatal(m.state().Last, m.alarm(), m.notes)
	}
}

func TestPastTimesAreNotActedOn(t *testing.T) {
	// Started at 23:05 with the time at 23:00: nothing this night.
	m := newMachine(t)
	m.boot("boot-two", time.Date(2027, 1, 4, 23, 5, 0, 0, m.loc))
	m.at("2027-01-04 23:06")
	m.run("2027-01-05 03:00")
	if m.offs != 0 {
		t.Fatal("acted on a time before the start")
	}
	// Saved at 23:20 with 23:15 as the time: nothing this night.
	m = newMachine(t)
	m.run("2027-01-04 23:19")
	m.offs = 0
	c := m.config()
	c.Days["mon"] = Day{"23:15", "07:00"}
	m.at("2027-01-04 23:20")
	m.save(c)
	m.run("2027-01-05 03:00")
	if m.offs != 0 {
		t.Fatal("acted on a time before the settings")
	}
}

func TestSettlingAfterStart(t *testing.T) {
	m := newMachine(t)
	m.boot("boot-two", time.Date(2027, 1, 4, 22, 55, 0, 0, m.loc))
	m.at("2027-01-04 22:56")
	m.run("2027-01-04 23:04")
	if m.offs != 0 {
		t.Fatal("switched off within ten minutes of the start")
	}
	m.run("2027-01-04 23:05")
	if m.offs != 1 {
		t.Fatal(m.notes)
	}
}

func TestClockNotYetSet(t *testing.T) {
	m := newMachine(t)
	m.set(time.Date(1970, 1, 5, 23, 0, 0, 0, m.loc))
	m.booted = m.now.Add(-time.Hour)
	m.set(m.now)
	m.tick()
	if _, err := os.Stat(m.e.planFile()); err == nil || m.offs != 0 {
		t.Fatal("planned with a clock in 1970")
	}
	st, err := m.e.Status(ctx)
	if err != nil || !strings.Contains(st.Message, "system clock") || !st.Next.Off.IsZero() {
		t.Fatal(st.Message, err)
	}
}

func TestClockJump(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 22:30")
	// NTP moves the clock over the time: a minute of running, an hour of wall.
	m.booted = m.booted.Add(time.Hour)
	m.at("2027-01-04 23:31")
	m.tick()
	if m.offs != 0 {
		t.Fatal("switched off because the clock jumped")
	}
	// Control: the same hour passing for real would have been acted on.
	n := newMachine(t)
	n.run("2027-01-04 22:30")
	n.at("2027-01-04 23:01")
	n.tick()
	if n.offs != 1 {
		t.Fatal("control")
	}
}

func TestDaylightSaving(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Helsinki")
	if err != nil {
		t.Fatal(err)
	}
	utc := func(m time.Month, d, hh, mm int) time.Time { return time.Date(2027, m, d, hh, mm, 0, 0, time.UTC) }
	for _, c := range []struct {
		got, want time.Time
		what      string
	}{
		{onDate(2027, 3, 28, 3, 30, loc), utc(3, 28, 1, 30), "03:30 that does not exist is 04:30 summer time"},
		{onDate(2027, 3, 28, 2, 59, loc), utc(3, 28, 0, 59), "before the spring change"},
		{onDate(2027, 3, 28, 4, 0, loc), utc(3, 28, 1, 0), "after the spring change"},
		{onDate(2027, 10, 31, 3, 30, loc), utc(10, 31, 0, 30), "03:30 twice is the first"},
		{onDate(2027, 10, 31, 4, 0, loc), utc(10, 31, 2, 0), "after the autumn change"},
	} {
		if !c.got.Equal(c.want) {
			t.Errorf("%s: %s, want %s", c.what, c.got.UTC(), c.want)
		}
	}
	// Once in the night the hour comes twice.
	m := newMachine(t)
	c := m.config()
	c.Days["sun"] = Day{"03:30", "07:00"}
	m.save(c)
	m.boot("b", utc(10, 30, 12, 0))
	m.set(utc(10, 30, 22, 0)) // Sunday 01:00 local
	var alarm int64
	for end := utc(10, 31, 3, 0); m.now.Before(end); m.set(m.now.Add(time.Minute)) {
		m.tick()
		// Read at once: the stand-in stays up, and half an hour later the plugin
		// takes the shutdown as failed and withdraws the alarm.
		if m.offs == 1 && alarm == 0 {
			alarm = m.alarm()
		}
	}
	if m.offs != 1 {
		t.Fatal("switched off", m.offs, "times")
	}
	// The night is an hour longer: wake at 07:00 wall time all the same.
	if alarm != utc(10, 31, 5, 0).Unix() {
		t.Fatal(time.Unix(alarm, 0).UTC())
	}
}

func (m *machine) card(name, supports string, on *string) {
	m.file("sys/class/net/"+name+"/address", mac+"\n")
	m.file("sys/class/net/"+name+"/type", "1\n")
	m.file("sys/class/net/"+name+"/device/x", "")
	m.answers["ethtool"] = func(a []string) (string, error) {
		if a[0] == "-s" {
			if strings.Contains(supports, a[3]) || a[3] == "d" {
				*on = a[3]
				return "", nil
			}
			return "", errors.New("not supported")
		}
		return "Settings for " + a[0] + ":\n\tSupports Wake-on: " + supports + "\n\tWake-on: " + *on + "\n", nil
	}
}

func TestWakeOnLan(t *testing.T) {
	m := newMachine(t)
	on := "d"
	m.card("eth0", "pumbg", &on)
	m.file("sys/class/net/veth0/address", "x\n") // no hardware: not listed
	c := m.config()
	c.WakeCards = []string{mac}
	m.save(c)
	for range 2 { // again at every start
		if err := m.e.Apply(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if on != "g" || m.state().Cards[mac] != "d" {
		t.Fatal(on, m.state().Cards)
	}
	cards, err := m.e.Cards(ctx)
	if err != nil || len(cards) != 1 || !cards[0].On || !cards[0].Supports {
		t.Fatal(cards, err)
	}
	if err := m.e.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if on != "d" || len(m.state().Cards) != 0 {
		t.Fatal("not put back", on, m.state().Cards)
	}
	// A card that cannot: it stays on.
	m.card("eth0", "d", &on)
	if err := m.e.Apply(ctx); err == nil {
		t.Fatal("control: a card without wake-on-LAN took it")
	}
	m.run("2027-01-05 01:30")
	if m.offs != 0 {
		t.Fatal("switched off with a card that cannot wake")
	}
}

func TestTryTheAlarm(t *testing.T) {
	m := newMachine(t)
	old := m.unix("2027-01-09 05:00")
	m.file("sys/class/rtc/rtc0/wakealarm", strconv.FormatInt(old, 10))
	text, err := m.e.Try()
	if err != nil || !strings.Contains(text, "Tue 5 Jan 07:00") || m.alarm() != old || m.offs != 0 {
		t.Fatal(text, err, m.alarm())
	}
	os.RemoveAll(m.root + "/sys/class/rtc")
	if _, err := m.e.Try(); err == nil {
		t.Fatal("control: no clock and the try went well")
	}
}

func TestSettings(t *testing.T) {
	m := newMachine(t)
	for name, content := range map[string]string{
		"damaged": "{", "bad time": `{"enabled":true,"days":{"mon":{"off":"11 PM","wake":"07:00"}}}`,
		"bad day": `{"days":{"monday":{}}}`, "warn": `{"warn_minutes":61}`, "wait": `{"wait_minutes":-1}`,
		"no off": `{"enabled":true}`, "no wake": `{"enabled":true,"days":{"mon":{"off":"23:00"}}}`,
	} {
		m.file("boot/settings.json", content)
		if _, err := Load(m.e.settings()); err == nil {
			t.Error(name, "was accepted")
		}
		if err := m.e.Tick(ctx); err == nil || m.offs != 0 {
			t.Error(name, "tick", err)
		}
		if st, err := m.e.Status(ctx); err != nil || st.Message == "" {
			t.Error(name, "status says nothing", err)
		}
	}
	os.Remove(m.e.settings())
	c, err := Load(m.e.settings())
	if err != nil || c.Enabled || !c.Waits("vm") {
		t.Fatal(c, err)
	}
	m.run("2027-01-05 01:00")
	if m.offs != 0 {
		t.Fatal("switched off without settings")
	}
}

func TestDamagedRecordKeepsItOn(t *testing.T) {
	m := newMachine(t)
	m.file("boot/state.json", "{")
	m.at("2027-01-04 23:00")
	if err := m.e.Tick(ctx); err == nil || m.offs != 0 {
		t.Fatal(err, m.offs)
	}
}

func TestStatusShape(t *testing.T) {
	m := newMachine(t)
	st, err := m.e.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"zone":"Europe/Helsinki"`, `"now":"2027-01-04T20:00:00+02:00"`,
		`"off":"2027-01-04T23:00:00+02:00"`, `"wake":"2027-01-05T07:00:00+02:00"`,
		`"cards":[]`, `"containers":[]`, `"holding":[]`, `"events":[]`, `"present":true`, `"offset":0`} {
		if !strings.Contains(string(b), want) {
			t.Error("missing", want, string(b))
		}
	}
}

// flushed records what was put on the medium, by path.
func flushed(t *testing.T) *[]string {
	t.Helper()
	var got []string
	old := flush
	flush = func(f *os.File) error {
		got = append(got, f.Name())
		return old(f)
	}
	t.Cleanup(func() { flush = old })
	return &got
}

// A record that a power cut must not lose: the file and the folder that names it.
func TestRecordAndFolderAreFlushed(t *testing.T) {
	m := newMachine(t)
	got := flushed(t)
	m.run("2027-01-04 23:00")
	if m.offs != 1 {
		t.Fatal("control: it did not switch off", m.offs)
	}
	if !slices.Contains(*got, m.e.Dir) {
		t.Fatal("the folder of the record was not flushed", *got)
	}
}

// MOS writes the settings without flushing them. A cut after that would bring
// back the old times, so applying them puts them on the stick.
func TestApplyFlushesSettings(t *testing.T) {
	m := newMachine(t)
	got := flushed(t)
	if err := m.e.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*got, m.e.settings()) || !slices.Contains(*got, m.e.Dir) {
		t.Fatal("not flushed", *got)
	}
}

func TestEmptyAndZeroedFilesKeepItOn(t *testing.T) {
	for _, file := range []string{"boot/settings.json", "boot/state.json"} {
		for name, content := range map[string]string{"empty": "", "zeros": strings.Repeat("\x00", 512), "half": `{"enabled":true,"days":{"mon":{"off":"2`} {
			m := newMachine(t)
			m.file(file, content)
			m.at("2027-01-04 23:00")
			if err := m.e.Tick(ctx); err == nil || m.offs != 0 {
				t.Error(file, name, err, m.offs)
			}
		}
	}
}

func TestDamagedRecordSaysWhatToDo(t *testing.T) {
	m := newMachine(t)
	m.file("boot/state.json", "")
	st, err := m.e.Status(ctx)
	if err != nil || !strings.Contains(st.Message, "delete") {
		t.Fatal(st.Message, err)
	}
}

// The time passed while the settings could not be read: somebody is at work on
// them, so that night is left out.
func TestDamagedSettingsOverTheTimeDropTheNight(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 22:50")
	m.file("boot/settings.json", "")
	for t2 := m.now; t2.Before(time.Unix(m.unix("2027-01-04 23:30"), 0)); t2 = t2.Add(time.Minute) {
		m.set(t2)
		if err := m.e.Tick(ctx); err == nil {
			t.Fatal("control: damaged settings were accepted")
		}
	}
	m.save(m.config())
	m.run("2027-01-05 01:30")
	if m.offs != 0 {
		t.Fatal("switched off after the time, when the settings could be read again")
	}
}

func TestPutBackIsReadBack(t *testing.T) {
	m := newMachine(t)
	on := "d"
	m.card("eth0", "pumbg", &on)
	c := m.config()
	c.WakeCards = []string{mac}
	m.save(c)
	if err := m.e.Apply(ctx); err != nil || on != "g" {
		t.Fatal("control", err, on)
	}
	// The program says yes and the card stays as it is.
	real := m.answers["ethtool"]
	m.answers["ethtool"] = func(a []string) (string, error) {
		if a[0] == "-s" {
			return "", nil
		}
		return real(a)
	}
	if err := m.e.Remove(ctx); err == nil || m.state().Cards[mac] != "d" {
		t.Fatal("the record was dropped though the card was not put back", err, m.state().Cards)
	}
}

func TestCardThatCannotBeAskedIsLeftAlone(t *testing.T) {
	m := newMachine(t)
	on := "d"
	m.card("eth0", "pumbg", &on)
	real := m.answers["ethtool"]
	m.answers["ethtool"] = func(a []string) (string, error) {
		if a[0] != "-s" {
			return "", errors.New("busy")
		}
		return real(a)
	}
	c := m.config()
	c.WakeCards = []string{mac}
	m.save(c)
	err := m.e.Apply(ctx)
	if err == nil || on != "d" || len(m.state().Cards) != 0 {
		t.Fatal("changed a card whose setting it could not read", err, on, m.state().Cards)
	}
}

// The times are wall clock times of the zone MOS is set to now.
func TestZoneChange(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 22:00") // 20:00 in London
	if err := errors.Join(os.Remove(m.e.Localtime), os.Symlink("/usr/share/zoneinfo/Europe/London", m.e.Localtime)); err != nil {
		t.Fatal(err)
	}
	m.run("2027-01-05 00:59") // 22:59 in London
	if m.offs != 0 {
		t.Fatal("switched off by the zone that was, at", m.now.In(time.UTC))
	}
	m.run("2027-01-05 01:00")
	if m.offs != 1 {
		t.Fatal("control: not at 23:00 of the new zone")
	}
}

func TestNotTonightHoldsWhenTheTimeIsMoved(t *testing.T) {
	m := newMachine(t)
	m.run("2027-01-04 22:00")
	if err := m.e.Skip(true); err != nil {
		t.Fatal(err)
	}
	c := m.config()
	c.Days["mon"] = Day{"23:30", "07:00"}
	m.save(c)
	m.run("2027-01-05 01:00")
	if m.offs != 0 {
		t.Fatal("switched off on a night that was left out")
	}
	// Control: the night after is not left out.
	m.run("2027-01-05 23:00")
	if m.offs != 1 {
		t.Fatal("control: the next night", m.offs)
	}
}

// A reason or a card the user turns on while the switch-off is being prepared.
func TestSettingsAddedDuringPreparationWin(t *testing.T) {
	for name, set := range map[string]func(c *Config){
		"container": func(c *Config) { c.Containers = []string{"backup"} },
		"card":      func(c *Config) { c.WakeCards = []string{mac} },
		"wait":      func(c *Config) { c.WaitMinutes = 30 },
		"reason":    func(c *Config) { c.Reasons = map[string]bool{"mover": false} },
	} {
		m := newMachine(t)
		m.duringPreparation(1, func() {
			c := m.config()
			set(&c)
			m.save(c)
		})
		m.run("2027-01-04 22:59")
		m.set(time.Unix(m.unix("2027-01-04 23:00"), 0))
		m.tick()
		if m.offs != 0 || m.alarm() != 0 {
			t.Error(name, "switched off with the settings that were", m.offs, m.alarm())
		}
	}
}

// The second look at the reasons can take long; the clock is read again after it.
func TestSlowChecksOverADeadline(t *testing.T) {
	for name, late := range map[string]string{"the wake": "2027-01-05 06:58", "the longest wait": "2027-01-05 01:30"} {
		m := newMachine(t)
		m.duringPreparation(2, func() {
			to := time.Unix(m.unix(late), 0)
			m.booted = m.booted.Add(0)
			m.set(to)
		})
		m.run("2027-01-04 23:00")
		if m.offs != 0 {
			t.Error(name, "passed during the checks and it switched off")
		}
	}
}

func TestWakeFiveMinutesAfter(t *testing.T) {
	m := newMachine(t)
	c := m.config()
	for _, d := range DayIDs {
		c.Days[d] = Day{"23:00", "23:05"}
	}
	m.save(c)
	m.run("2027-01-04 22:59")
	m.set(time.Unix(m.unix("2027-01-04 23:00")+2, 0)) // cron is never on the dot
	m.tick()
	if m.offs != 1 || m.alarm() != m.unix("2027-01-04 23:05") {
		t.Fatal(m.offs, m.alarm(), m.notes)
	}
}

func TestClockThatMayNotWake(t *testing.T) {
	m := newMachine(t)
	m.file("sys/class/rtc/rtc0/device/power/wakeup", "disabled\n")
	if _, err := m.e.Try(); err == nil {
		t.Error("the try went well on a clock that may not wake the machine")
	}
	m.run("2027-01-05 01:30")
	if m.offs != 0 {
		t.Fatal("switched off with a clock that may not wake it")
	}
	c := m.config()
	c.WakeClock = false
	m.save(c)
	m.run("2027-01-05 23:00")
	if m.offs != 1 {
		t.Fatal("control: without wake by clock it goes off", m.offs)
	}
}

// An alarm that something else had set is there again when the shutdown fails.
func TestFailedShutdownPutsTheAlarmBack(t *testing.T) {
	m := newMachine(t)
	other := m.unix("2027-01-09 05:00")
	m.file("sys/class/rtc/rtc0/wakealarm", strconv.FormatInt(other, 10))
	m.run("2027-01-04 23:00")
	if m.offs != 1 || m.alarm() != m.unix("2027-01-05 07:00") {
		t.Fatal("control", m.offs, m.alarm())
	}
	m.set(time.Unix(m.unix("2027-01-04 23:45"), 0))
	m.tick()
	if m.said("did not") != 1 || m.alarm() != other {
		t.Fatal(m.alarm(), other, m.notes)
	}
}

// Two rsync daemons on their own ports only wait; a child of one is at work.
func TestTwoIdleRsyncDaemons(t *testing.T) {
	m := newMachine(t)
	for pid, parent := range map[int]int{10: 1, 11: 1} {
		m.proc(pid, "rsync", "rsync", "--daemon")
		m.file("proc/"+strconv.Itoa(pid)+"/stat", strconv.Itoa(pid)+" (rsync) S "+strconv.Itoa(parent)+" 0 0\n")
	}
	c := m.config()
	if h := m.e.Holding(ctx, c); slices.ContainsFunc(h, func(x Hold) bool { return strings.Contains(x.Text, "rsync") }) {
		t.Fatal("two idle daemons count as a copy", h)
	}
	m.proc(12, "rsync", "rsync", "--daemon")
	m.file("proc/12/stat", "12 (rsync) S 11 0 0\n")
	if h := m.e.Holding(ctx, c); !slices.ContainsFunc(h, func(x Hold) bool { return strings.Contains(x.Text, "rsync") }) {
		t.Fatal("control: a daemon with a child of its own", h)
	}
}

// Removing the plugin waits for a switch-off that is being prepared.
func TestRemoveWaitsForTheTick(t *testing.T) {
	m := newMachine(t)
	unlock, err := m.e.lock("tick", true)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- m.e.Remove(ctx) }()
	select {
	case <-done:
		t.Fatal("did not wait")
	case <-time.After(200 * time.Millisecond):
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
