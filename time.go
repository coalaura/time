package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type options struct {
	version bool
	explain bool
	full    bool
}

type outputTracker struct {
	file  *os.File
	wrote bool
}

var Version = "dev"

func (tracker *outputTracker) Write(data []byte) (int, error) {
	written, err := tracker.file.Write(data)
	if written > 0 {
		tracker.wrote = true
	}

	return written, err
}

func main() {
	flags, args := parseArgs(os.Args[1:])

	if flags.version {
		fmt.Printf("time %s\n", Version)

		os.Exit(0)
	}

	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: time [-f|--full] [-e|--explain] [-v|--version] <command> [args...]")

		os.Exit(1)
	}

	cmd := exec.Command(args[0], args[1:]...)

	stdout := outputTracker{file: os.Stdout}
	stderr := outputTracker{file: os.Stderr}

	cmd.Stdin = os.Stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	totalStart := time.Now()

	setupStart := time.Now()
	startErr := cmd.Start()
	execStart := time.Now()
	setup := execStart.Sub(setupStart)

	if startErr != nil {
		fmt.Fprintf(os.Stderr, "time: failed to start command: %v\n", startErr)

		os.Exit(1)
	}

	handle := acquireHandle(cmd)
	defer releaseHandle(handle)

	ioResult := collectIOBeforeWait(cmd.Process.Pid)
	waitErr := cmd.Wait()

	var execTime time.Duration

	if !ioResult.exitedAt.IsZero() {
		execTime = ioResult.exitedAt.Sub(execStart)
	} else {
		execTime = time.Since(execStart)
	}

	real := time.Since(totalStart)

	stats := collectStats(handle, cmd.ProcessState, setup, execTime, real)

	var ioEntries []StatEntry

	if s, ok := any(stats).(statsWithIO); ok {
		ioEntries = s.ioEntries(ioResult.data)
	}

	if stdout.wrote || stderr.wrote {
		fmt.Fprintln(os.Stderr)
	}

	printStats(stats.entries(), ioEntries, flags.explain, flags.full)

	if waitErr == nil {
		os.Exit(0)
	}

	if exitErr, ok := waitErr.(*exec.ExitError); ok {
		os.Exit(exitCode(exitErr))
	}

	fmt.Fprintf(os.Stderr, "time: failed to run command: %v\n", waitErr)

	os.Exit(1)
}

func parseArgs(args []string) (options, []string) {
	var flags options

	for index, arg := range args {
		if len(arg) < 2 || arg[0] != '-' {
			return flags, args[index:]
		}

		if arg[1] == '-' {
			switch arg {
			case "--":
				return flags, args[index+1:]
			case "--version":
				flags.version = true
			case "--explain":
				flags.explain = true
			case "--full":
				flags.full = true
			}

			continue
		}

		var consumed bool

		for _, flag := range arg[1:] {
			switch flag {
			case 'v':
				flags.version = true
			case 'e':
				flags.explain = true
			case 'f':
				flags.full = true
			default:
				continue
			}

			consumed = true
		}

		if !consumed {
			return flags, args[index:]
		}
	}

	return flags, nil
}

func formatTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}

	if d == 0 {
		return "0s"
	}

	type unit struct {
		value  time.Duration
		suffix string
	}

	units := []unit{
		{time.Hour, "h"},
		{time.Minute, "m"},
		{time.Second, "s"},
		{time.Millisecond, "ms"},
		{time.Microsecond, "µs"},
	}

	var b strings.Builder

	b.Grow(16)

	for _, unit := range units {
		if d < unit.value {
			continue
		}

		count := d / unit.value
		d -= count * unit.value

		if b.Len() > 0 {
			b.WriteByte(' ')
		}

		b.WriteString(strconv.FormatInt(int64(count), 10))
		b.WriteString(unit.suffix)
	}

	if b.Len() == 0 {
		b.WriteString(strconv.FormatInt(int64(d/time.Nanosecond), 10))
		b.WriteString("ns")
	}

	return b.String()
}

func exitCode(err *exec.ExitError) int {
	if err == nil {
		return 0
	}

	if status, ok := err.Sys().(syscall.WaitStatus); ok {
		return status.ExitStatus()
	}

	return 1
}
