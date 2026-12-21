// SPDX-License-Identifier: Unlicense OR MIT

package video

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"

	"komarugram/pkg/program"
)

// The memory an FFmpeg or ffprobe that reads a stranger's file may take
// (program.StartLimited): a hostile file must not take the machine's. A
// decoder keeps its reference pictures, those its threads work on, and
// those of the filters, a few dozen bytes a pixel of the source at most,
// over what the program itself takes.
const (
	// ProbeMemory bounds ffprobe, and an FFmpeg that decodes sound.
	ProbeMemory = 256 << 20
	// baseMemory is what a decoding FFmpeg takes besides its pictures.
	baseMemory = 384 << 20
	// pixelMemory is how much a decoding FFmpeg may take a pixel of the
	// source.
	pixelMemory = 64
)

// DecodeMemory is the most an FFmpeg decoding the pictures of a source of
// size may take.
func DecodeMemory(size image.Point) uint64 {
	return baseMemory + uint64(max(size.X, 1))*uint64(max(size.Y, 1))*pixelMemory
}

// LimitArgs are the arguments that bound a single allocation of FFmpeg's to
// memory too (-max_alloc, every FFmpeg's): where the system only watches
// a program's memory, one allocation of more than it never gets made.
func LimitArgs(memory uint64) []string {
	// FFmpeg reads it as a long, 32 bits on Windows.
	return []string{"-max_alloc", strconv.FormatUint(min(memory, 1<<31-1), 10)}
}

// rawOutputArgs end the command of an FFmpeg that writes pictures of pixFmt
// to its standard output, raw. The encoder takes one thread: raw pictures
// gain nothing from more, and by default it takes as many as the machine has
// cores, each with a stack that RLIMIT_DATA counts, so on a many-core machine
// the bound fails the start ("ff_frame_thread_encoder_init failed").
func rawOutputArgs(pixFmt string) []string {
	return []string{"-pix_fmt", pixFmt, "-threads", "1", "-f", "rawvideo", "-"}
}

// limited is an FFmpeg started with its memory bounded, and whether it
// was killed for taking more.
type limited struct {
	memory   uint64
	exceeded atomic.Bool
}

// idleArgs have an FFmpeg or ffprobe wait for its standard input, for
// program.Reserved: it reads it to tell its format.
var idleArgs = []string{"-hide_banner", "-loglevel", "quiet", "-i", "pipe:0"}

// Limits are the limits of the FFmpeg or ffprobe at path that may take
// memory: what it reserves as it starts is not counted in it. That is its
// libraries', the same whatever it reads: SVT-AV1's .bss alone is 128 MiB,
// in every FFmpeg that links it, and would leave a program that decodes
// sound under 256 MiB about a hundred.
func Limits(path string, memory uint64) program.Limits {
	return program.Limits{Memory: memory, Reserved: program.Reserved(path, idleArgs...)}
}

// ended ends an FFmpeg that writes its standard error to stderr, once:
// exec copies stderr there in a goroutine of its own, done only when Wait
// returns, so what FFmpeg said is read after it (said), never before.
type ended struct {
	cmd    *exec.Cmd
	stderr *strings.Builder
	done   bool
}

// end kills the FFmpeg, if it still runs, and waits for it.
func (e *ended) end() {
	if e.done {
		return
	}
	e.done = true
	_ = e.cmd.Process.Kill()
	_ = e.cmd.Wait()
}

// said is what the FFmpeg wrote to its standard error, once it ended.
func (e *ended) said() string {
	e.end()
	return strings.TrimSpace(e.stderr.String())
}

// startLimited starts cmd with its memory bounded to memory.
func startLimited(cmd *exec.Cmd, memory uint64) (*limited, error) {
	l := &limited{memory: memory}
	if err := program.StartLimited(cmd, Limits(cmd.Path, memory), func() { l.exceeded.Store(true) }); err != nil {
		return nil, err
	}
	return l, nil
}

// explain is err, or ErrMemory with the bound when the program was killed
// for taking more.
func (l *limited) explain(err error) error {
	if l != nil && l.exceeded.Load() {
		return fmt.Errorf("%w (%d MiB)", program.ErrMemory, l.memory>>20)
	}
	return err
}

// outputLimited is cmd.Output, cmd's memory bounded to memory.
func outputLimited(cmd *exec.Cmd, memory uint64) ([]byte, error) {
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	l, err := startLimited(cmd, memory)
	if err != nil {
		return nil, err
	}
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			exit.Stderr = stderr.Bytes()
		}
		return out.Bytes(), l.explain(err)
	}
	return out.Bytes(), nil
}
