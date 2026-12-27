package checks

import (
	"strings"
	"time"
)

// Commands from the host. The case name follows, and a newline ends the line.
const (
	CmdRun = "run "
	// CmdWrong runs a case with one wrong expected value.
	CmdWrong = "wrong "
)

// Done is printed after every command.
const Done = "DONE"

// ReadyInterval is how often a waiting board prints READY.
const ReadyInterval = 300 * time.Millisecond

// Console is the serial connection to the host.
type Console interface {
	// ReadByte returns an error if there is no byte.
	ReadByte() (byte, error)
	Println(line string)
}

// Serve runs cases for the host and never returns. It prints READY only while
// it waits for a command.
func Serve(c Console, flash Flash) {
	// End a line that a crash left unfinished.
	c.Println("")
	for {
		name, wrong := waitCommand(c)
		found := false
		for _, one := range Cases {
			if one.Name == name {
				found = true
				Run(one, flash, c.Println, wrong)
			}
		}
		if !found {
			c.Println("UNKNOWN " + name)
		}
		c.Println(Done)
		// A repeated command must not run the case again.
		for {
			if _, err := c.ReadByte(); err != nil {
				break
			}
		}
	}
}

func waitCommand(c Console) (name string, wrong bool) {
	var line []byte
	var next time.Time
	for {
		b, err := c.ReadByte()
		switch {
		case err != nil:
			if now := time.Now(); !now.Before(next) {
				c.Println("READY")
				next = now.Add(ReadyInterval)
			}
			time.Sleep(time.Millisecond)
		case b == '\n':
			if name, ok := strings.CutPrefix(string(line), CmdRun); ok {
				return name, false
			}
			if name, ok := strings.CutPrefix(string(line), CmdWrong); ok {
				return name, true
			}
			line = line[:0]
		case len(line) < 32:
			line = append(line, b)
		}
	}
}
