package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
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

func (d *dashboard) run(parent context.Context, launch func(context.Context) error) error {
	saved, err := stty(os.Stdin, "-g")
	if err != nil {
		return errors.New("--tui requires an interactive terminal with stty")
	}
	if _, err := stty(os.Stdout, "size"); err != nil {
		return errors.New("--tui requires terminal output")
	}
	if _, err := stty(os.Stdin, "-echo", "-icanon", "min", "0", "time", "1"); err != nil {
		return err
	}
	defer stty(os.Stdin, saved)
	fmt.Print("\033[?1049h\033[?25l")
	defer fmt.Print("\033[0m\033[?25h\033[?1049l")
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	resize := make(chan os.Signal, 1)
	signal.Notify(resize, syscall.SIGWINCH)
	defer signal.Stop(resize)
	width, height := terminalSize()
	done := make(chan error, 1)
	go func() {
		err := launch(ctx)
		if err != nil {
			err = d.failures(err)
		}
		done <- err
	}()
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
	var last []accountState
	lastSelected := -1
	selected := 0
	var keys [32]byte
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return <-done
		case <-resize:
			last = nil
			width, height = terminalSize()
		case m = <-updates:
			last = nil
		default:
		}
		rows := d.snapshot()
		if selected != lastSelected || !slices.Equal(rows, last) {
			fmt.Print(renderDashboard(rows, m, selected, width, height))
			last, lastSelected = rows, selected
		}
		// VTIME wakes the loop every 100 ms without leaving a blocked input reader.
		n, err := os.Stdin.Read(keys[:])
		if err != nil && err != io.EOF {
			cancel()
			<-done
			return err
		}
		for _, key := range keys[:n] {
			switch key {
			case 'q', 3:
				cancel()
				return <-done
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

func available(s string) string {
	if s == "" {
		return "n/a"
	}
	return s
}
