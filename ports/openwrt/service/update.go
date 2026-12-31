//go:build jetkvm_openwrt

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	kvm "github.com/jetkvm/kvm"
)

const updateSocket = "/var/run/routerkvm/update.sock"
const installer = base + "/install.sh"

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$`)

func newer(ctx context.Context, version string) bool {
	if len(version) > 48 || !releaseVersion.MatchString(version) {
		return false
	}
	out, err := exec.CommandContext(ctx, "apk", "version", "-t", kvm.ProfileAppVersion, version).Output()
	return err == nil && strings.TrimSpace(string(out)) == "<"
}

// The HTTP process can request only an explicit version. The broker rechecks
// the latest stable release, signature and single-package upgrade plan.
func listenUpdates() error {
	if err := os.Remove(updateSocket); err != nil && !os.IsNotExist(err) {
		return err
	}
	l, err := net.Listen("unix", updateSocket)
	if err != nil {
		return err
	}
	if err = os.Chown(updateSocket, 0, webID); err != nil {
		l.Close()
		return err
	}
	if err = os.Chmod(updateSocket, 0660); err != nil {
		l.Close()
		return err
	}
	go func() {
		defer l.Close()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(3 * time.Second))
			line, err := bufio.NewReaderSize(c, 64).ReadSlice('\n')
			if err == nil {
				version := strings.TrimSuffix(string(line), "\n")
				if newer(context.Background(), version) {
					cmd := exec.Command(installer, "--update", version)
					cmd.Dir = "/"
					cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
					cmd.Stderr = os.Stderr
					if cmd.Start() == nil {
						fmt.Fprintln(c, "started")
						c.Close()
						_ = cmd.Wait()
						continue
					}
				}
			}
			c.Close()
		}
	}()
	return nil
}

var updateCheck sync.Mutex

func (a *app) updates(w http.ResponseWriter, r *http.Request) {
	if !a.authorized(r) {
		http.Error(w, "Unauthorized", 401)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "POST required", 405)
		return
	}
	var input struct{ Action, Version string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&input) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	switch input.Action {
	case "check":
		if !updateCheck.TryLock() {
			http.Error(w, "Busy", 409)
			return
		}
		defer updateCheck.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		b, e := exec.CommandContext(ctx, installer, "--latest").Output()
		version := strings.TrimSpace(string(b))
		if e != nil || !releaseVersion.MatchString(version) {
			http.Error(w, "Release unavailable", 502)
			return
		}
		j(w, 200, map[string]any{"version": version, "available": newer(ctx, version)})
	case "install":
		if !newer(r.Context(), input.Version) {
			http.Error(w, "Invalid upgrade", 400)
			return
		}
		c, e := net.DialTimeout("unix", updateSocket, time.Second)
		if e == nil {
			defer c.Close()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			fmt.Fprintln(c, input.Version)
			if line, _ := bufio.NewReader(c).ReadString('\n'); line == "started\n" {
				j(w, 202, map[string]bool{"started": true})
				return
			}
		}
		http.Error(w, "Updater unavailable", 503)
	default:
		http.Error(w, "Invalid operation", 400)
	}
}
