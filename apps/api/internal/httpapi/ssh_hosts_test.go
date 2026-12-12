package httpapi

import (
	"crypto/rand"
	"net/http"
	"strings"
	"testing"

	"github.com/coachpo/cloudex/apps/api/internal/control"
	"golang.org/x/crypto/ssh"
)

// Probe runs before authentication to the remote Host. Keep it separate from
// credential submission so a UI mistake cannot send credentials to an unpinned host.
func TestSSHHostRegistrationBoundaries(t *testing.T) {
	db := newDB(t)
	a := newTestAPI(t, &control.Control{Store: db})
	a.call(http.MethodPost, "/hosts/ssh/probe", map[string]string{"address": "example:22"}, 401, nil)
	a.call(http.MethodPost, "/hosts/ssh", map[string]string{}, 401, nil)
	a.login()
	a.expectProblem("POST", "/hosts/ssh/probe", map[string]string{"address": "example:22", "password": "fixture"}, 400, "INVALID_REQUEST")
	a.expectProblem("POST", "/hosts/ssh/probe", map[string]string{"address": "example:70000"}, 400, "INVALID_REQUEST")
	a.expectProblem("POST", "/hosts/ssh", map[string]string{"name": "remote", "address": "example:22", "username": "tester", "password": "fixture"}, 400, "INVALID_REQUEST")
	hostKey, _ := testSSHKey(t)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey.PublicKey())))
	input := map[string]string{"name": "remote", "address": "example:22", "username": "tester", "password": "fixture"}
	for _, invalid := range []string{"restrict " + line, "# comment\n" + line, "wrong-type " + strings.Fields(line)[1]} {
		input["host_key"] = invalid
		a.expectProblem("POST", "/hosts/ssh", input, 400, "INVALID_REQUEST")
	}
	// A bare key plus a comment reaches the (unconfigured) connection manager.
	input["host_key"] = line + " test host\n"
	a.expectProblem("POST", "/hosts/ssh", input, 503, "SSH_UNAVAILABLE")
	ca, _ := testSSHKey(t)
	cert := &ssh.Certificate{Key: hostKey.PublicKey(), CertType: ssh.HostCert, ValidPrincipals: []string{"example"}, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	a.expectProblem("POST", "/hosts/ssh", map[string]string{
		"name": "remote", "address": "example:22", "username": "tester", "password": "fixture",
		"host_key": string(ssh.MarshalAuthorizedKey(cert)),
	}, 400, "INVALID_REQUEST")
	hosts, err := db.Hosts(t.Context())
	if err != nil || len(hosts) != 1 {
		t.Fatalf("rejected registration changed Host list: %d, %v", len(hosts), err)
	}
}
