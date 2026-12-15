package main

import (
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const (
	brokerFrameMax = 16 << 20
	brokerTokenEnv = "PIVOTFLOW_ACP_BROKER_TOKEN"
)

type brokerSpawnRequest struct {
	Token   string            `json:"token"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Cwd     string            `json:"cwd"`
	Env     map[string]string `json:"env"`
}

type brokerReady struct {
	URL string `json:"url"`
}

type childBrokerProcess struct {
	cmd        *exec.Cmd
	url        string
	token      string
	done       chan error
	stdoutPath string
	stderrPath string
	closeOnce  sync.Once
	closeErr   error
}

func startChildBroker(executable, output string) (*childBrokerProcess, error) {
	token, err := randomBase64URL(24)
	if err != nil {
		return nil, err
	}
	readyPath := filepath.Join(output, "logs", "acp-broker.ready.json")
	stdoutPath := filepath.Join(output, "logs", "acp-broker.stdout.log")
	stderrPath := filepath.Join(output, "logs", "acp-broker.stderr.log")
	_ = os.Remove(readyPath)
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		return nil, err
	}
	stderr, err := os.Create(stderrPath)
	if err != nil {
		_ = stdout.Close()
		return nil, err
	}
	command := exec.Command(executable, "--child-broker", "-listen", "127.0.0.1:0", "-ready-file", readyPath)
	command.Env = append(os.Environ(), brokerTokenEnv+"="+token)
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}
	_ = stdout.Close()
	_ = stderr.Close()
	done := make(chan error, 1)
	go func() {
		done <- command.Wait()
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if data, err := os.ReadFile(readyPath); err == nil {
			var ready brokerReady
			if err := json.Unmarshal(data, &ready); err == nil && ready.URL != "" {
				return &childBrokerProcess{
					cmd: command, url: ready.URL, token: token, done: done,
					stdoutPath: stdoutPath, stderrPath: stderrPath,
				}, nil
			}
		}
		select {
		case waitErr := <-done:
			return nil, fmt.Errorf("child broker exited before ready: %v (stderr: %s)", waitErr, readTextFile(stderrPath))
		default:
		}
		if time.Now().After(deadline) {
			_ = killProcessTree(command.Process.Pid)
			return nil, fmt.Errorf("child broker did not become ready (stderr: %s)", readTextFile(stderrPath))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (b *childBrokerProcess) Close() error {
	if b == nil {
		return nil
	}
	b.closeOnce.Do(func() {
		if b.cmd != nil && b.cmd.Process != nil {
			_ = killProcessTree(b.cmd.Process.Pid)
		}
		select {
		case <-b.done:
			b.closeErr = nil
		case <-time.After(10 * time.Second):
			if b.cmd != nil && b.cmd.Process != nil {
				_ = b.cmd.Process.Kill()
			}
			b.closeErr = errors.New("child broker did not exit after termination")
		}
	})
	return b.closeErr
}

func runChildBroker(args []string) int {
	flags := flag.NewFlagSet("l02-child-broker", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	listen := flags.String("listen", "127.0.0.1:0", "loopback listen address")
	readyFile := flags.String("ready-file", "", "path for the ready JSON")
	if err := flags.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *readyFile == "" {
		fmt.Fprintln(os.Stderr, "missing -ready-file")
		return 2
	}
	token := os.Getenv(brokerTokenEnv)
	if token == "" {
		fmt.Fprintln(os.Stderr, "missing broker token")
		return 2
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = listener.Close() }()
	readyData, err := json.Marshal(brokerReady{URL: listener.Addr().String()})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(*readyFile), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.WriteFile(*readyFile, append(readyData, '\n'), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	logger := log.New(os.Stderr, "child-broker ", log.LstdFlags|log.LUTC|log.Lmicroseconds)
	logger.Printf("ready url=%s", listener.Addr().String())
	for {
		connection, err := listener.Accept()
		if err != nil {
			logger.Printf("accept: %v", err)
			return 1
		}
		go handleBrokerConnection(connection, token, logger)
	}
}

func handleBrokerConnection(connection net.Conn, token string, logger *log.Logger) {
	defer func() { _ = connection.Close() }()
	_ = connection.SetReadDeadline(time.Now().Add(30 * time.Second))
	kind, payload, err := readBrokerFrame(connection)
	if err != nil {
		return
	}
	if kind != 'S' {
		_ = writeBrokerFrame(connection, 'X', []byte("first frame must be a spawn request"))
		return
	}
	var request brokerSpawnRequest
	if err := json.Unmarshal(payload, &request); err != nil {
		_ = writeBrokerFrame(connection, 'X', []byte("invalid spawn request: "+err.Error()))
		return
	}
	if len(request.Token) != len(token) || subtle.ConstantTimeCompare([]byte(request.Token), []byte(token)) != 1 {
		_ = writeBrokerFrame(connection, 'X', []byte("invalid broker token"))
		return
	}
	_ = connection.SetReadDeadline(time.Time{})
	if request.Command == "" {
		_ = writeBrokerFrame(connection, 'X', []byte("spawn command is empty"))
		return
	}
	command := exec.Command(request.Command, request.Args...)
	command.Dir = request.Cwd
	command.Env = brokerEnvironment(request.Env)
	stdin, err := command.StdinPipe()
	if err != nil {
		_ = writeBrokerFrame(connection, 'X', []byte(err.Error()))
		return
	}
	stdout, stdoutWriter, err := os.Pipe()
	if err != nil {
		_ = writeBrokerFrame(connection, 'X', []byte(err.Error()))
		return
	}
	stderr, stderrWriter, err := os.Pipe()
	if err != nil {
		_ = stdout.Close()
		_ = stdoutWriter.Close()
		_ = writeBrokerFrame(connection, 'X', []byte(err.Error()))
		return
	}
	command.Stdout = stdoutWriter
	command.Stderr = stderrWriter
	if err := command.Start(); err != nil {
		_ = stdout.Close()
		_ = stdoutWriter.Close()
		_ = stderr.Close()
		_ = stderrWriter.Close()
		_ = writeBrokerFrame(connection, 'X', []byte(err.Error()))
		return
	}
	_ = stdoutWriter.Close()
	_ = stderrWriter.Close()
	pid := command.Process.Pid
	logger.Printf("spawn pid=%d command=%s", pid, request.Command)
	ack, _ := json.Marshal(map[string]int{"pid": pid})
	if err := writeBrokerFrame(connection, 'A', ack); err != nil {
		_ = killProcessTree(pid)
		return
	}

	var writeMu sync.Mutex
	send := func(kind byte, data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = connection.SetWriteDeadline(time.Now().Add(30 * time.Second))
		return writeBrokerFrame(connection, kind, data)
	}
	stdoutDone := make(chan struct{})
	stderrDone := make(chan struct{})
	go pumpBrokerStream(stdout, 'O', send, stdoutDone)
	go pumpBrokerStream(stderr, 'R', send, stderrDone)
	waitDone := make(chan struct{})
	go func() {
		waitErr := command.Wait()
		exitCode := 0
		if waitErr != nil {
			var exitError *exec.ExitError
			if errors.As(waitErr, &exitError) {
				exitCode = exitError.ExitCode()
			} else {
				exitCode = -1
			}
		}
		<-stdoutDone
		<-stderrDone
		payload := make([]byte, 4)
		binary.BigEndian.PutUint32(payload, uint32(int32(exitCode)))
		_ = send('E', payload)
		close(waitDone)
		_ = connection.Close()
	}()

readLoop:
	for {
		kind, payload, err := readBrokerFrame(connection)
		if err != nil {
			_ = killProcessTree(pid)
			break
		}
		switch kind {
		case 'I':
			if len(payload) > 0 {
				if _, err := stdin.Write(payload); err != nil {
					_ = killProcessTree(pid)
					break readLoop
				}
			}
		case 'C':
			_ = stdin.Close()
		case 'K':
			_ = killProcessTree(pid)
		}
	}
	<-waitDone
	_ = stdout.Close()
	_ = stderr.Close()
}

func pumpBrokerStream(reader io.Reader, kind byte, send func(byte, []byte) error, done chan<- struct{}) {
	defer close(done)
	buffer := make([]byte, 32*1024)
	for {
		read, err := reader.Read(buffer)
		if read > 0 {
			if send(kind, buffer[:read]) != nil {
				_, _ = io.Copy(io.Discard, reader)
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func brokerEnvironment(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for name, value := range values {
		result = append(result, name+"="+value)
	}
	return result
}

func readBrokerFrame(reader io.Reader) (byte, []byte, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(reader, header); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(header[1:])
	if size > brokerFrameMax {
		return 0, nil, fmt.Errorf("broker frame too large: %d", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, nil, err
	}
	return header[0], payload, nil
}

func writeBrokerFrame(writer io.Writer, kind byte, payload []byte) error {
	header := make([]byte, 5)
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:], uint32(len(payload)))
	if err := writeAll(writer, header); err != nil {
		return err
	}
	return writeAll(writer, payload)
}

func writeAll(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := writer.Write(data)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		data = data[written:]
	}
	return nil
}
