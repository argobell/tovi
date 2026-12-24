//go:build darwin || linux

package session_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/argobell/tovi/ai"
)

func TestShortWrite(t *testing.T) {
	if os.Getenv("TOVI_TEST_SHORT_WRITE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestShortWrite$")
		cmd.Env = append(os.Environ(), "TOVI_TEST_SHORT_WRITE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ)
	dir := t.TempDir()
	s := createSession(t, dir)
	path := filepath.Join(dir, s.Header().ID+".jsonl")
	var prefix []byte
	for i := 0; i < 2; i++ {
		capped := limit
		capped.Cur = uint64(len(prefix) + 256)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &capped); err != nil {
			t.Fatal(err)
		}
		_, writeErr := s.AppendMessage(ai.NewUserMessage(ai.Text(strings.Repeat("x", 4096))))
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(writeErr, syscall.EFBIG) || len(s.Entries()) != i {
			t.Fatalf("entries %d, write error %v", len(s.Entries()), writeErr)
		}
		if i == 0 {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed creation left a file: %v", err)
			}
		} else if !bytes.Equal(readFile(t, path), prefix) {
			t.Fatal("short write changed the previous history")
		}
		id := appendMessage(t, s, ai.NewUserMessage(ai.Text("ok")))
		if openSession(t, path).LeafID() != id {
			t.Fatal("could not resume after a short write")
		}
		prefix = readFile(t, path)
	}
}
