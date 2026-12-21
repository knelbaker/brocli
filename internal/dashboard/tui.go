package dashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"roblox-cli/internal/browser"
	"roblox-cli/resolve"
	"slices"
	"strings"
	"syscall"
	"time"
)

func stty(terminal *os.File, args ...string) (string, error) {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = terminal
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func terminalSize() (int, int) {
	size, _ := stty(os.Stdout, "size")
	var height, width int
	fmt.Sscan(size, &height, &width)
	if height <= 0 || width <= 0 {
		return 80, 24
	}
	return width, height
}

// Run draws the dashboard until q or Ctrl+C, launching each account with
// launch. path is the directory the picker starts in.
func (d *Dashboard) Run(parent context.Context, path string, launch browser.LaunchFunc) error {
	directory, err := filepath.Abs(path)
	if err != nil {
		return errors.New("cannot resolve account directory")
	}
	saved, err := stty(os.Stdin, "-g")
	if err != nil {
		return errors.New("dashboard requires an interactive terminal with stty. Use --no-tui with a file for logs")
	}
	if _, err := stty(os.Stdout, "size"); err != nil {
		return errors.New("dashboard requires terminal output. Use --no-tui with a file for logs")
	}
	if _, err := stty(os.Stdin, "-echo", "-icanon", "min", "0", "time", "1"); err != nil {
		return err
	}
	defer stty(os.Stdin, saved)
	fmt.Print("\033[?1049h\033[?25l")
	defer fmt.Print("\033[0m\033[?25h\033[?1049l")
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	watch := &watcher{capture: browser.StreamSession}
	defer watch.close()
	d.names = newUsernameCache(ctx)
	picker := filePicker{dir: directory, cache: d.names}
	picking := len(d.accounts) == 0
	if picking {
		picker.open(directory)
	}
	resize := make(chan os.Signal, 1)
	signal.Notify(resize, syscall.SIGWINCH)
	defer signal.Stop(resize)
	width, height := terminalSize()
	for i := range d.accounts {
		d.start(ctx, i, launch)
	}
	finish := func() error {
		cancel()
		d.sessions.Wait()
		failed := 0
		for _, r := range d.snapshot() {
			if browser.FailedState(r.state) {
				failed++
			}
		}
		if failed > 0 {
			return d.failures(fmt.Errorf("%d of %d browser sessions failed", failed, len(d.rows)))
		}
		return nil
	}
	notice := ""
	var noticeUntil time.Time
	updates := make(chan measurements, 1)
	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		var prev measurements
		for ctx.Err() == nil {
			prev = measure(ctx, d.snapshot(), prev)
			select {
			case updates <- prev:
			case <-ctx.Done():
				return
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	var m measurements
	var menu *actionMenu
	var destination *destinationPrompt
	var last []accountState
	lastSelected := -1
	lastNotice := ""
	selected := 0
	spawn := func(files []string, launchChoice browser.LaunchFunc) {
		startedTotal := 0
		var spawnErr error
		for _, file := range files {
			first, started, err := d.spawn(ctx, file, launchChoice)
			if err != nil {
				spawnErr = err
			}
			if started > 0 && startedTotal == 0 {
				selected = first
			}
			startedTotal += started
		}
		if spawnErr != nil {
			picker.message = spawnErr.Error()
		} else {
			noticeUntil = time.Now().Add(2 * time.Second)
			notice = fmt.Sprintf("Launching %d session(s)", startedTotal)
			if startedTotal == 0 {
				notice = "Already active"
			}
			picking = false
		}
	}
	type lookupResult struct {
		id  string
		err error
	}
	var pending chan lookupResult
	var cancelLookup context.CancelFunc
	var keys [32]byte
	for {
		ready := pending
		if destination != nil && destination.escape != 0 {
			ready = nil
		}
		select {
		case <-ctx.Done():
			return finish()
		case result := <-ready:
			cancelLookup()
			pending = nil
			lastSelected = -1
			if result.err != nil {
				destination.message = result.err.Error()
			} else {
				spawn(destination.files, d.DestinationLauncher(true, result.id))
				destination = nil
			}
		case <-resize:
			lastSelected = -1
			width, height = terminalSize()
		case m = <-updates:
			lastSelected = -1
		default:
		}
		if notice != "" && time.Now().After(noticeUntil) {
			notice = ""
			lastSelected = -1
		}
		for destination != nil && len(destination.results) > 0 {
			result := <-destination.results
			destination.names[result.index] = result.name
			lastSelected = -1
		}
		for len(picker.results) > 0 {
			result := <-picker.results
			picker.names[result.index] = result.name
			if picking && destination == nil {
				lastSelected = -1
			}
		}
		for len(d.actionResults) > 0 {
			notice, noticeUntil = (<-d.actionResults).notice(), time.Now().Add(3*time.Second)
			lastSelected = -1
		}
		rows := d.snapshot()
		shown := notice
		if shown == "" {
			shown = watch.notice()
		}
		if selected != lastSelected || shown != lastNotice || !slices.Equal(rows, last) {
			if destination != nil {
				fmt.Print(destination.view(width, height))
			} else if picking {
				fmt.Print(picker.view(width, height))
			} else if menu != nil {
				fmt.Print(menu.view(rows[selected], countRunning(rows), width, height))
			} else {
				fmt.Print(renderDashboard(rows, m, selected, width, height, shown))
			}
			last, lastSelected, lastNotice = rows, selected, shown
		}
		// VTIME wakes the loop every 100 ms without leaving a blocked input reader.
		n, err := os.Stdin.Read(keys[:])
		if err != nil && err != io.EOF {
			finish()
			return err
		}
		if n == 0 && destination != nil && destination.escape != 0 {
			if destination.escape == 27 {
				if pending != nil {
					cancelLookup()
					pending = nil
				}
				destination.stopNames()
				destination = nil
				lastSelected = -1
			} else {
				destination.escape = 0
			}
		}
		for i, key := range keys[:n] {
			if key == 3 || (key == 'q' && destination == nil) {
				return finish()
			}
			if picking {
				lastSelected = -1
				var files []string
				launchChoice := launch
				if destination != nil {
					if pending != nil {
						if key == 27 {
							destination.escape = 27
						} else if destination.escape == 27 && (key == '[' || key == 'O') {
							destination.escape = key
						} else {
							destination.escape = 0
						}
						continue
					}
					if !destination.key(key) {
						continue
					}
					if destination.mode == usernameMode {
						lookupCtx, stop := context.WithCancel(ctx)
						cancelLookup = stop
						pending = make(chan lookupResult, 1)
						destination.message = "Looking up " + destination.username + "..."
						go func(name string, out chan<- lookupResult) {
							id, err := resolve.PlayerID(lookupCtx, name)
							out <- lookupResult{id, err}
						}(destination.username, pending)
						continue
					}
					destination.stopNames()
					files = destination.files
					launchChoice = d.DestinationLauncher(destination.mode == playerMode, destination.id)
					destination = nil
				} else {
					if key == 27 && i == n-1 && len(d.rows) > 0 {
						picking = false
						continue
					}
					files = picker.key(key)
					if len(files) > 0 && d.DestinationLauncher != nil {
						destination = newDestinationPrompt(ctx, files, resolve.PlaceName)
						continue
					}
				}
				if len(files) > 0 {
					spawn(files, launchChoice)
				}
				continue
			}
			if menu != nil {
				lastSelected = -1
				choice, all, done := menu.key(key, i == n-1)
				if done {
					menu = nil
				}
				if choice != nil {
					noticeUntil = time.Now().Add(3 * time.Second)
					switch {
					case all:
						notice = fmt.Sprintf("Running %s on %d account(s)", choice.Name, d.runActionAll(*choice))
					case d.runAction(selected, *choice):
						notice = fmt.Sprintf("Running %s on line %d", choice.Name, rows[selected].line)
					default:
						notice = "Account is not running or already has an action"
					}
				}
				continue
			}
			if notice != "" {
				notice = ""
				lastSelected = -1
			}
			switch key {
			case 'e':
				if len(d.rows) > 0 {
					menu = d.openActions()
					lastSelected = -1
				}
			case 'c':
				if d.cancelAction(selected) {
					notice, noticeUntil = "Cancelling action", time.Now().Add(2*time.Second)
					lastSelected = -1
				}
			case 'r':
				go d.names.resolve(d.accounts[selected].Token)
			case 'x':
				d.stop(selected)
			case 's':
				d.start(ctx, selected, d.rows[selected].launch)
			case 'w':
				if selected < len(rows) {
					r := rows[selected]
					label := r.name
					if label == "" {
						label = fmt.Sprintf("line %d", r.line)
					}
					if err := watch.toggle(r.ctx, label, browser.LiveState(r.state)); err != nil {
						notice, noticeUntil = err.Error(), time.Now().Add(2*time.Second)
					}
				}
			case 'a':
				picker.open(picker.dir)
				picking = true
				lastSelected = -1
			case 'j', 'B':
				selected = min(len(d.rows)-1, selected+1)
			case 'k', 'A':
				selected = max(0, selected-1)
			case 'g':
				selected = 0
			case 'G':
				selected = len(d.rows) - 1
			}
		}
	}
}

func countRunning(rows []accountState) int {
	n := 0
	for _, r := range rows {
		if browser.LiveState(r.state) {
			n++
		}
	}
	return n
}

func available(s string) string {
	if s == "" {
		return "n/a"
	}
	return s
}
