package apple

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/portpowered/go-icloud/pkg/dependencies/bridge"
	pb "github.com/portpowered/go-icloud/pkg/dependencymodels/bridgepb"
	"google.golang.org/protobuf/proto"
)

type pushSocket struct {
	reads  int
	id     string
	closed bool
}

func (s *pushSocket) Close() error                             { s.closed = true; return nil }
func (s *pushSocket) SendBinary(context.Context, []byte) error { return nil }
func (s *pushSocket) ReadMessage(context.Context) ([]byte, error) {
	s.reads++
	switch s.reads {
	case 1:
		return proto.Marshal(&pb.ServerMessage{Connection: &pb.ConnectionResponse{Status: proto.Uint64(0), PushTokenBase64: []byte("dGVzdA==")}})
	case 2:
		if s.id != "" {
			data := fmt.Sprintf(`{"sessionUUID":%q,"flowid":%q,"txnid":"test_W","nextStep":2}`, s.id, s.id)
			return proto.Marshal(&pb.ServerMessage{Push: &pb.PushMessage{Topic: []byte("com.apple.idms"), MessageId: proto.Uint64(1), Payload: []byte(data)}})
		}
	}
	return nil, io.ErrUnexpectedEOF
}

func TestDevicePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("APPLE_2FA_CODE", "")
	socket := new(pushSocket)
	verified, trusted := false, false
	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/appleauth/auth":
			if r.Header.Get("Accept") != "text/html" {
				t.Fatal("missing HTML bootstrap")
			}
			page := `<script class="boot_args">{"direct":{"twoSV":{"sourceAppId":42,"bridgeInitiateData":{"apnsEnvironment":"prod","apnsTopic":"com.apple.idms"}}}}</script>`
			return &http.Response{StatusCode: 409, Body: io.NopCloser(strings.NewReader(page))}, nil
		case "/appleauth/auth/bridge/step/0":
			var body map[string]string
			if r.Header.Get("X-Apple-App-Id") != "42" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["ptkn"] == "" {
				t.Fatal("invalid device request")
			}
			socket.id = body["sessionUUID"]
		case "/appleauth/auth/verify/trusteddevice/securitycode":
			verified = socket.id != "" && socket.reads == 2
		case "/appleauth/auth/2sv/trust":
			trusted = verified
		default:
			t.Fatal("unexpected verification route")
		}
		return jsonResp(204, nil, nil), nil
	})
	a := newAuthClient(rt, defaultEndpoints(false), "test")
	defer a.closeIdle()
	a.openSocket = func(context.Context, string) (bridge.Socket, error) { return socket, nil }
	var out strings.Builder
	err := a.handle2FA(t.Context(), bufio.NewReader(strings.NewReader("012345\n")), &out)
	if err != nil || !trusted || !socket.closed || strings.Contains(out.String(), "Warning") {
		t.Fatalf("device flow failed: %v %s", err, out.String())
	}
}

func TestRejectUntrustedSocket(t *testing.T) {
	if _, err := openAppleSocket(t.Context(), "wss://example.invalid/v2/test"); err == nil {
		t.Fatal("accepted foreign socket")
	}
}
