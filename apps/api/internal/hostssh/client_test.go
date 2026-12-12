package hostssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func hostCertificate(t *testing.T, host ssh.Signer) ssh.Signer {
	t.Helper()
	cert := &ssh.Certificate{Key: host.PublicKey(), CertType: ssh.HostCert, ValidPrincipals: []string{"localhost"}, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, signer(t)); err != nil {
		t.Fatal(err)
	}
	certified, err := ssh.NewCertSigner(cert, host)
	if err != nil {
		t.Fatal(err)
	}
	return certified
}

func testHost(t *testing.T, config *ssh.ServerConfig, accept func(ssh.NewChannel)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			raw, err := l.Accept()
			if err != nil {
				return
			}
			serving.Go(func() {
				defer raw.Close()
				server, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for ch := range channels {
					serving.Go(func() { accept(ch) })
				}
			})
		}
	})
	t.Cleanup(func() { l.Close(); serving.Wait() })
	return l.Addr().String()
}

func TestPinBeforeSendingPassword(t *testing.T) {
	host := signer(t)
	certified := hostCertificate(t, host)
	var authCalls atomic.Int32
	config := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
		authCalls.Add(1)
		return nil, nil
	}}
	config.AddHostKey(host)
	config.AddHostKey(certified)
	address := testHost(t, config, nil)
	key, err := Probe(t.Context(), address)
	if err != nil || !bytes.Equal(key.Marshal(), host.PublicKey().Marshal()) {
		t.Fatalf("probe did not return the bare public key: %v", err)
	}
	cfg := Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(signer(t).PublicKey()))}
	if _, err := Connect(t.Context(), cfg); !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("changed key: %v", err)
	}
	cfg.HostKey = string(ssh.MarshalAuthorizedKey(certified.PublicKey()))
	if client, err := Connect(t.Context(), cfg); !errors.Is(err, ErrHostKeyChanged) {
		if client != nil {
			client.Close()
		}
		t.Fatalf("certificate pin must require host-key re-verification: %v", err)
	}
	if authCalls.Load() != 0 {
		t.Fatal("credentials sent before host key confirmation")
	}
	cfg.HostKey = string(ssh.MarshalAuthorizedKey(key))
	c, err := Connect(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if authCalls.Load() != 1 {
		t.Fatal("confirmed host did not receive credentials")
	}
}

func TestProbeRejectsCertificateOnlyHost(t *testing.T) {
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(hostCertificate(t, signer(t)))
	if _, err := Probe(t.Context(), testHost(t, config, nil)); err == nil {
		t.Fatal("probe succeeded without a bare host public key")
	}
}

func TestProbeSelectsAKeyUsableForAuthentication(t *testing.T) {
	// This host has migrated to Ed25519 but still advertises its old RSA/SHA-1 key.
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaSigner, err := ssh.NewSignerFromKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ssh.NewSignerWithAlgorithms(rsaSigner.(ssh.AlgorithmSigner), []string{ssh.KeyAlgoRSA})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(old)
	cfg.AddHostKey(signer(t))
	address := testHost(t, cfg, nil)
	key, err := Probe(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Connect(t.Context(), Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(key))})
	if err != nil {
		t.Fatalf("could not connect with freshly probed key: %v", err)
	}
	c.Close()
}

func TestDockerStreamDeadlineIsolationAndHalfClose(t *testing.T) {
	config := &ssh.ServerConfig{NoClientAuth: true}
	host := signer(t)
	config.AddHostKey(host)
	unblock := make(chan struct{})
	var opened atomic.Int32
	address := testHost(t, config, func(in ssh.NewChannel) {
		ch, reqs, err := in.Accept()
		if err != nil {
			return
		}
		defer ch.Close()
		req := <-reqs
		if req == nil {
			return
		}
		req.Reply(req.Type == "exec", nil)
		if opened.Add(1) == 1 {
			<-unblock
			return
		}
		p, err := io.ReadAll(ch)
		if err == nil {
			ch.Write(p)
		}
	})
	defer close(unblock)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(host.PublicKey()))})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	stalled, err := c.DialDocker(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	if err := stalled.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := stalled.Write(make([]byte, 8<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("stalled channel write: %v", err)
	}
	next, err := c.DialDocker(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.SetDeadline(time.Now().Add(time.Second))
	payload := []byte("full duplex")
	if _, err := next.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := next.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(next)
	if err != nil || !bytes.Equal(reply, payload) {
		t.Fatalf("reply after half-close = %q, %v", reply, err)
	}
}

// sessionLimitedHost refuses session channels beyond limit on each connection
// with the reason OpenSSH sends once MaxSessions is reached. Accepted sessions
// echo their input. A connection numbered by stall, counting from 1 in accept
// order, leaves requests beyond the limit unanswered instead.
func sessionLimitedHost(t *testing.T, limit int32, stall func(int32) bool) (address string, host ssh.Signer, connections *atomic.Int32) {
	t.Helper()
	host = signer(t)
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(host)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	connections = new(atomic.Int32)
	var accepted atomic.Int32
	var serving sync.WaitGroup
	serving.Go(func() {
		for {
			raw, err := l.Accept()
			if err != nil {
				return
			}
			number := accepted.Add(1)
			serving.Go(func() {
				defer raw.Close()
				// Let a failing test end instead of waiting for the client to close.
				defer context.AfterFunc(t.Context(), func() { raw.Close() })()
				server, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				connections.Add(1)
				defer connections.Add(-1)
				defer server.Close()
				go ssh.DiscardRequests(requests)
				var sessions atomic.Int32
				for in := range channels {
					if sessions.Add(1) > limit {
						sessions.Add(-1)
						if stall == nil || !stall(number) {
							in.Reject(ssh.ConnectionFailed, "open failed")
						}
						continue
					}
					serving.Go(func() {
						defer sessions.Add(-1)
						ch, reqs, err := in.Accept()
						if err != nil {
							return
						}
						defer ch.Close()
						req := <-reqs
						if req == nil {
							return
						}
						req.Reply(req.Type == "exec", nil)
						io.Copy(ch, ch)
					})
				}
			})
		}
	})
	t.Cleanup(func() { l.Close(); serving.Wait() })
	return l.Addr().String(), host, connections
}

func TestDockerStreamsBeyondServerSessionLimit(t *testing.T) {
	address, host, connections := sessionLimitedHost(t, 2, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(host.PublicKey()))})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var streams []net.Conn
	for i := range 5 {
		stream, err := c.DialDocker(ctx, "", "")
		if err != nil {
			t.Fatalf("stream %d beyond the per-connection session limit: %v", i+1, err)
		}
		defer stream.Close()
		streams = append(streams, stream)
	}
	for i, stream := range streams {
		payload := []byte{byte('a' + i)}
		reply := make([]byte, 1)
		stream.SetDeadline(time.Now().Add(time.Second))
		if _, err := stream.Write(payload); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(stream, reply); err != nil || !bytes.Equal(reply, payload) {
			t.Fatalf("stream %d echoed %q, %v", i+1, reply, err)
		}
	}
	if got := connections.Load(); got != 3 {
		t.Fatalf("five streams with two sessions per connection used %d connections, want 3", got)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(2 * time.Second)
	for connections.Load() != 0 && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := connections.Load(); got != 0 {
		t.Fatalf("closing the client left %d SSH connections open", got)
	}
}

func TestDockerStreamsStopAtConnectionLimit(t *testing.T) {
	address, host, connections := sessionLimitedHost(t, 1, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(host.PublicKey()))})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for range maxConnections {
		stream, err := c.DialDocker(ctx, "", "")
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
	}
	_, err = c.DialDocker(ctx, "", "")
	var rejected *ssh.OpenChannelError
	if !errors.As(err, &rejected) || !strings.Contains(err.Error(), "MaxSessions") {
		t.Fatalf("stream beyond the connection limit returned %v", err)
	}
	if got := connections.Load(); got != maxConnections {
		t.Fatalf("connection limit opened %d connections, want %d", got, maxConnections)
	}
}

func TestUnansweredExtraConnectionIsReplaced(t *testing.T) {
	// The second connection stops answering once it carries its one session.
	address, host, connections := sessionLimitedHost(t, 1, func(connection int32) bool { return connection == 2 })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(host.PublicKey()))})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.answerTimeout = time.Second
	for range 2 {
		stream, err := c.DialDocker(ctx, "", "")
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
	}
	stream, err := c.DialDocker(ctx, "", "")
	if err != nil {
		t.Fatalf("a stream behind an unanswering connection: %v", err)
	}
	defer stream.Close()
	stream.SetDeadline(time.Now().Add(time.Second))
	reply := make([]byte, 1)
	if _, err := stream.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(stream, reply); err != nil || reply[0] != 'x' {
		t.Fatalf("stream on the replacement connection echoed %q, %v", reply, err)
	}
	until := time.Now().Add(2 * time.Second)
	for connections.Load() != 2 && time.Now().Before(until) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := connections.Load(); got != 2 {
		t.Fatalf("%d connections remain, want the first and the replacement", got)
	}
}

func TestClosedClientOpensNoExtraConnection(t *testing.T) {
	address, host, connections := sessionLimitedHost(t, 1, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Connect(ctx, Config{Address: address, User: "operator", Password: "test", HostKey: string(ssh.MarshalAuthorizedKey(host.PublicKey()))})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := c.DialDocker(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	// A caller can pass the first connection's refusal just before Close.
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	if _, err := c.DialDocker(ctx, "", ""); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("a closing client opened a stream: %v", err)
	}
	if got := connections.Load(); got != 1 {
		t.Fatalf("a closing client logged in again: %d connections", got)
	}
	c.Close()
}
