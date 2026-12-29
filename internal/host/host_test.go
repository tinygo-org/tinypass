package host

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.bug.st/serial"
)

// textPort is a port on which the board prints some lines and stays open.
type textPort struct {
	serial.Port
	*strings.Reader
	closed chan struct{}
}

func (p textPort) ResetInputBuffer() error     { return nil }
func (p textPort) Write(b []byte) (int, error) { return len(b), nil }
func (p textPort) Close() error                { close(p.closed); return nil }

func (p textPort) Read(b []byte) (int, error) {
	if p.Len() == 0 {
		<-p.closed
	}
	return p.Reader.Read(b)
}

// TestReaderEnds fails if the goroutine that reads the port is still there after
// the port is closed, because synctest waits for it.
func TestReaderEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := textPort{Reader: strings.NewReader("DONE\nREADY\n"), closed: make(chan struct{})}
		RunSession(port, Options{Timeout: time.Minute})
		port.Close()
	})
}
