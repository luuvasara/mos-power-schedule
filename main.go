// mos-power-schedule switches a MOS server off at set times and wakes it again.
// usage: mos-power-schedule status | apply | skip | unskip | test | tick | start | remove
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"time"

	"powerschedule/internal/power"
)

// env is the real machine; tests point it elsewhere.
var env = func() *power.Env {
	return &power.Env{
		Sys:       "/sys",
		Proc:      "/proc",
		RunDir:    "/run/mos-power-schedule",
		Dir:       "/boot/optional/plugins/power-schedule",
		SnapRaid:  "/run/snapraid",
		MoverLock: "/run/mos-mover/lock",
		Localtime: "/etc/localtime",
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, find(name), args...)
			cmd.Env = append(os.Environ(), "LC_ALL=C")
			cmd.WaitDelay = time.Second
			out, err := cmd.Output()
			return string(out), err
		},
		Look: func(name string) bool { _, err := os.Stat(find(name)); return err == nil },
		Now:  time.Now,
		// MOS's own way, as its API does it.
		Poweroff: func() error { return exec.Command("/sbin/poweroff").Run() },
		Notify:   notify,
	}
}

// find looks where MOS keeps its programs: cron's PATH may lack sbin.
func find(name string) string {
	for _, dir := range []string{"/usr/sbin/", "/usr/bin/", "/sbin/", "/bin/", "/usr/local/sbin/", "/usr/local/bin/"} {
		if _, err := os.Stat(dir + name); err == nil {
			return dir + name
		}
	}
	return "/usr/bin/" + name
}

func notify(title, message, priority string) error {
	c, err := net.DialTimeout("unix", "/var/run/mos-notify.sock", 2*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	return json.NewEncoder(c).Encode(map[string]string{"title": title, "message": message, "priority": priority})
}

func run(args []string, out io.Writer) error {
	usage := errors.New("usage: mos-power-schedule status | apply | skip | unskip | test | tick | start | remove")
	if len(args) != 1 {
		return usage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	e := env()
	var answer any = map[string]bool{"ok": true}
	var err error
	switch args[0] {
	case "status":
		answer, err = e.Status(ctx)
	case "apply":
		err = e.Apply(ctx)
	case "skip", "unskip":
		err = e.Skip(args[0] == "skip")
	case "test":
		var text string
		text, err = e.Try()
		answer = map[string]any{"ok": true, "text": text}
	case "tick": // cron, every minute
		return e.Tick(ctx)
	case "start": // MOS has started: the cards again
		return e.Apply(ctx)
	case "remove":
		return e.Remove(ctx)
	default:
		return usage
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(answer)
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
