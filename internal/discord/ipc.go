package discord

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Frame opcodes of Discord's local IPC protocol.
const (
	opHandshake uint32 = iota
	opFrame
	opClose
	opPing
	opPong
)

const (
	ioTimeout = 5 * time.Second
	// maxFrame bounds how much a misbehaving peer can make us allocate.
	maxFrame = 1 << 20
	// codeInvalidClientID is the close code for an unknown application ID.
	codeInvalidClientID = 4000
)

var errInvalidAppID = errors.New("discord rejected the application ID")

type frame struct {
	op      uint32
	payload []byte
}

// message is the subset of Discord's replies that we look at.
type message struct {
	Evt  string `json:"evt"`
	Data struct {
		Message string `json:"message"`
	} `json:"data"`
}

func writeFrame(conn net.Conn, op uint32, payload []byte) error {
	buf := make([]byte, 8, 8+len(payload))
	binary.LittleEndian.PutUint32(buf[0:], op)
	binary.LittleEndian.PutUint32(buf[4:], uint32(len(payload)))
	if err := conn.SetWriteDeadline(time.Now().Add(ioTimeout)); err != nil {
		return fmt.Errorf("set write deadline: %w", err)
	}
	if _, err := conn.Write(append(buf, payload...)); err != nil {
		return fmt.Errorf("write frame: %w", err)
	}
	return nil
}

func writeJSON(conn net.Conn, op uint32, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}
	return writeFrame(conn, op, payload)
}

func readFrame(r io.Reader) (frame, error) {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return frame{}, fmt.Errorf("read frame header: %w", err)
	}
	size := binary.LittleEndian.Uint32(header[4:])
	if size > maxFrame {
		return frame{}, fmt.Errorf("frame of %d bytes exceeds the %d byte limit", size, maxFrame)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return frame{}, fmt.Errorf("read frame payload: %w", err)
	}
	return frame{op: binary.LittleEndian.Uint32(header[:4]), payload: payload}, nil
}

// handshake identifies the application and waits for Discord's READY event.
func handshake(conn net.Conn, appID string) error {
	if err := writeJSON(conn, opHandshake, map[string]any{"v": 1, "client_id": appID}); err != nil {
		return err
	}
	if err := conn.SetReadDeadline(time.Now().Add(ioTimeout)); err != nil {
		return fmt.Errorf("set read deadline: %w", err)
	}
	f, err := readFrame(conn)
	if err != nil {
		return err
	}
	if f.op == opClose {
		return closeError(f.payload)
	}
	var msg message
	if err := json.Unmarshal(f.payload, &msg); err != nil {
		return fmt.Errorf("decode handshake reply: %w", err)
	}
	if f.op != opFrame || msg.Evt != "READY" {
		return fmt.Errorf("unexpected handshake reply (opcode %d, event %q)", f.op, msg.Evt)
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return fmt.Errorf("clear read deadline: %w", err)
	}
	return nil
}

func closeError(payload []byte) error {
	var reason struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(payload, &reason); err != nil {
		return fmt.Errorf("decode close reason: %w", err)
	}
	if reason.Code == codeInvalidClientID {
		return fmt.Errorf("%w: %s", errInvalidAppID, reason.Message)
	}
	return fmt.Errorf("discord closed the connection: %s (code %d)", reason.Message, reason.Code)
}

// socketPaths lists where a Discord client may listen, in the order to try.
// Flatpak and Snap builds use a subdirectory of the runtime directory.
func socketPaths(getenv func(string) string) []string {
	var dirs []string
	if runtimeDir := getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		dirs = append(dirs,
			runtimeDir,
			filepath.Join(runtimeDir, "app", "com.discordapp.Discord"),
			filepath.Join(runtimeDir, "snap.discord"),
		)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		if dir := getenv(key); dir != "" {
			dirs = append(dirs, dir)
		}
	}
	dirs = append(dirs, "/tmp")

	paths := make([]string, 0, len(dirs)*10)
	for _, dir := range dirs {
		for i := range 10 {
			paths = append(paths, filepath.Join(dir, "discord-ipc-"+strconv.Itoa(i)))
		}
	}
	return paths
}

// dialSocket connects to the first Discord client that is listening.
func dialSocket(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	for _, path := range socketPaths(os.Getenv) {
		conn, err := d.DialContext(ctx, "unix", path)
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, errors.New("no running Discord client found")
}
