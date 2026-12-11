package main

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
)

func TestServeLinkReplacesConnectionAfterReenrollment(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var dialed []*grpc.ClientConn
	dial := func() (*grpc.ClientConn, error) {
		// The client connects lazily; nothing listens at this address.
		conn, err := grpc.NewClient("passthrough:///127.0.0.1:1", grpc.WithTransportCredentials(insecure.NewCredentials()))
		dialed = append(dialed, conn)
		return conn, err
	}
	sessions := make(chan grpc.ClientConnInterface, 2)
	ended := make(chan struct{}, 2)
	run := func(session context.Context, conn grpc.ClientConnInterface) error {
		sessions <- conn
		<-session.Done()
		ended <- struct{}{}
		return nil
	}
	reconnect := make(chan struct{}, 1)
	served := make(chan error, 1)
	go func() { served <- serveLink(ctx, dial, run, reconnect) }()
	first := <-sessions
	reconnect <- struct{}{}
	select {
	case <-ended:
	case <-ctx.Done():
		t.Fatal("the Agent kept running on the connection opened with the old key")
	}
	select {
	case second := <-sessions:
		if second == first {
			t.Fatal("the Agent restarted on the old connection")
		}
	case <-ctx.Done():
		t.Fatal("the Agent did not restart on a new connection")
	}
	if state := dialed[0].GetState(); state != connectivity.Shutdown {
		t.Fatalf("the old connection is %s, want it closed", state)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatalf("serveLink returned %v after its context ended", err)
	}
	if len(dialed) != 2 || dialed[1].GetState() != connectivity.Shutdown {
		t.Fatalf("serveLink dialed %d connections and left the last one open", len(dialed))
	}
}
