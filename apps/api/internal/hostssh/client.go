// Package hostssh connects the control plane to a Docker host over SSH.
package hostssh

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Config identifies one host and its pinned OpenSSH public key.
type Config struct {
	Address, User, HostKey           string
	Password, PrivateKey, Passphrase string
}

// Client is an authenticated connection to a Docker host. Each Docker API
// stream runs in an SSH session, and SSH servers cap sessions per connection
// (OpenSSH MaxSessions defaults to 10). Streams beyond that cap open on extra
// connections that use the same pinned host key and credentials. Liveness
// checks and TCP forwarding use the first connection.
type Client struct {
	*ssh.Client
	address string
	config  *ssh.ClientConfig

	dialing sync.Mutex // serializes opening sessions on extra connections
	mu      sync.Mutex
	extra   []*ssh.Client
	closed  bool
	// answerTimeout overrides sessionAnswerTimeout in tests.
	answerTimeout time.Duration
}

const (
	// maxConnections bounds the connections to one host when its server
	// refuses further sessions on each of them.
	maxConnections = 8
	// An extra connection that cannot answer a session request within this
	// time is closed. Its liveness is not otherwise monitored.
	sessionAnswerTimeout = 5 * time.Second
)

var ErrHostKeyChanged = errors.New("SSH host key has changed")
var errHostCertificate = errors.New("SSH host certificates are not supported")

// ParseHostPublicKey parses a single bare OpenSSH public key for pinning.
func ParseHostPublicKey(value string) (ssh.PublicKey, error) {
	line := strings.TrimSpace(value)
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(options) != 0 || len(rest) != 0 || strings.ContainsAny(line, "\r\n\x00") || strings.Fields(line)[0] != key.Type() {
		return nil, errors.New("invalid SSH host public key")
	}
	if _, ok := key.(*ssh.Certificate); ok {
		return nil, errHostCertificate
	}
	return key, nil
}

// Probe retrieves a bare host public key and stops before user authentication.
func Probe(ctx context.Context, address string) (ssh.PublicKey, error) {
	var hostKey ssh.PublicKey
	retrieved := errors.New("SSH host key retrieved")
	// Pin the public key even on servers that also advertise a certificate.
	algorithms := slices.DeleteFunc(ssh.SupportedAlgorithms().HostKeys, func(algorithm string) bool {
		return strings.Contains(algorithm, "-cert-v01@")
	})
	_, err := handshake(ctx, address, &ssh.ClientConfig{
		HostKeyAlgorithms: algorithms,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if _, ok := key.(*ssh.Certificate); ok {
				return errHostCertificate
			}
			hostKey = key
			return retrieved
		},
	})
	if errors.Is(err, retrieved) {
		return hostKey, nil
	}
	return nil, err
}

func Connect(ctx context.Context, cfg Config) (*Client, error) {
	pinned, err := ParseHostPublicKey(cfg.HostKey)
	if err != nil {
		if errors.Is(err, errHostCertificate) {
			// A stored certificate requires fresh verification of the bare key.
			return nil, fmt.Errorf("%w: %w", ErrHostKeyChanged, err)
		}
		return nil, err
	}
	if cfg.User == "" {
		return nil, errors.New("SSH username required")
	}
	var auth ssh.AuthMethod
	switch {
	case cfg.PrivateKey != "" && cfg.Password == "":
		var signer ssh.Signer
		if cfg.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(cfg.PrivateKey), []byte(cfg.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(cfg.PrivateKey))
		}
		if err != nil {
			return nil, errors.New("cannot unlock SSH private key")
		}
		auth = ssh.PublicKeys(signer)
	case cfg.Password != "" && cfg.PrivateKey == "" && cfg.Passphrase == "":
		auth = ssh.Password(cfg.Password)
	default:
		return nil, errors.New("provide an SSH password or private key")
	}
	algorithms := []string{pinned.Type()}
	if pinned.Type() == ssh.KeyAlgoRSA {
		algorithms = []string{ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSASHA512}
	}
	config := &ssh.ClientConfig{
		User: cfg.User, Auth: []ssh.AuthMethod{auth}, HostKeyAlgorithms: algorithms,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if !bytes.Equal(pinned.Marshal(), key.Marshal()) {
				return ErrHostKeyChanged
			}
			return nil
		},
	}
	client, err := dial(ctx, cfg.Address, config)
	if err != nil {
		return nil, err
	}
	return &Client{Client: client, address: cfg.Address, config: config}, nil
}

func dial(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	client, err := handshake(ctx, address, config)
	var negotiation *ssh.AlgorithmNegotiationError
	if errors.As(err, &negotiation) && negotiation.What == "host key" {
		return nil, ErrHostKeyChanged
	}
	return client, err
}

// Close closes the first connection and every extra connection.
func (c *Client) Close() error {
	c.mu.Lock()
	c.closed = true
	extra := c.extra
	c.extra = nil
	c.mu.Unlock()
	for _, conn := range extra {
		conn.Close()
	}
	return c.Client.Close()
}

// A server rejects a session channel once the connection reaches its session
// limit. OpenSSH reports this as "connect failed"; other servers may use
// another reason.
func sessionRefused(err error) bool {
	var rejected *ssh.OpenChannelError
	return errors.As(err, &rejected)
}

func (c *Client) openSession(ctx context.Context) (ssh.Channel, <-chan *ssh.Request, error) {
	ch, reqs, err := c.Client.OpenChannel("session", nil)
	if !sessionRefused(err) {
		return ch, reqs, err
	}
	c.dialing.Lock()
	defer c.dialing.Unlock()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	c.mu.Lock()
	extra, closed := slices.Clone(c.extra), c.closed
	c.mu.Unlock()
	if closed {
		return nil, nil, net.ErrClosed
	}
	for _, conn := range extra {
		// A closed extra connection fails here too; its watcher removes it.
		if ch, reqs, err := c.answer(conn); err == nil {
			return ch, reqs, nil
		}
	}
	if len(extra)+1 >= maxConnections {
		slog.Warn("SSH host refused another session on every connection; raise MaxSessions in its sshd configuration",
			"address", c.address, "connections", maxConnections)
		return nil, nil, fmt.Errorf("SSH host refused another session on %d connections; raise MaxSessions in its sshd configuration: %w", maxConnections, err)
	}
	conn, err := dial(ctx, c.address, c.config)
	if err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		conn.Close()
		return nil, nil, net.ErrClosed
	}
	c.extra = append(c.extra, conn)
	c.mu.Unlock()
	go func() {
		conn.Wait()
		c.mu.Lock()
		c.extra = slices.DeleteFunc(c.extra, func(other *ssh.Client) bool { return other == conn })
		c.mu.Unlock()
	}()
	return c.answer(conn)
}

// answer opens a session on an extra connection. Requests on a connection are
// answered in order, so a connection that does not answer in time is broken;
// closing it ends the request and lets its watcher remove it.
func (c *Client) answer(conn *ssh.Client) (ssh.Channel, <-chan *ssh.Request, error) {
	type opened struct {
		ch   ssh.Channel
		reqs <-chan *ssh.Request
		err  error
	}
	done := make(chan opened, 1)
	go func() {
		ch, reqs, err := conn.OpenChannel("session", nil)
		done <- opened{ch, reqs, err}
	}()
	timer := time.NewTimer(cmp.Or(c.answerTimeout, sessionAnswerTimeout))
	defer timer.Stop()
	select {
	case result := <-done:
		return result.ch, result.reqs, result.err
	case <-timer.C:
		conn.Close()
		if result := <-done; result.err == nil {
			result.ch.Close()
		}
		return nil, nil, errors.New("SSH host did not answer a session request")
	}
}

func handshake(ctx context.Context, address string, cfg *ssh.ClientConfig) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, channels, requests, err := ssh.NewClientConn(conn, address, cfg)
	if !stop() {
		conn.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return ssh.NewClient(c, channels, requests), nil
}

// DialDocker opens a Docker API stream. Pinning the socket in the fixed command
// keeps a remote CLI context from silently selecting a different host's daemon.
func (c *Client) DialDocker(ctx context.Context, _, _ string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	done := make(chan result)
	go func() {
		conn, err := c.dockerSession(ctx)
		select {
		case done <- result{conn, err}:
		case <-ctx.Done():
			if conn != nil {
				conn.Close()
			}
		}
	}()
	select {
	case res := <-done:
		return res.conn, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) dockerSession(ctx context.Context) (net.Conn, error) {
	ch, reqs, err := c.openSession(ctx)
	if err != nil {
		return nil, err
	}
	go ssh.DiscardRequests(reqs)
	go io.Copy(io.Discard, ch.Stderr())
	stop := context.AfterFunc(ctx, func() { ch.Close() })
	cmd := struct{ Command string }{"docker --host=unix:///var/run/docker.sock system dial-stdio"}
	ok, err := ch.SendRequest("exec", true, ssh.Marshal(cmd))
	if !stop() {
		return nil, ctx.Err()
	}
	if err != nil || !ok {
		ch.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("SSH host rejected Docker dial-stdio")
	}
	return newStreamConn(ch), nil
}
