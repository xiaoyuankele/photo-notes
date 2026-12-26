package editing

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"time"
)

// The upstream v0.24.6 control protocol is JSON-lines on loopback. Authenticate
// the server first: after a crash another process could have taken the port.
// No protocol methods, credentials or raw errors are exposed to the WebView.
type pcClient struct {
	net.Conn
	scanner *bufio.Scanner
	seq     int
}

var (
	errConnection = errors.New("无法连接摄影手记启动的 PhotoCraft，请检查编辑窗口或稍后重试")
	errAuth       = errors.New("无法验证 PhotoCraft 连接，请保存并退出该编辑器后重试")
	errRejected   = errors.New("PhotoCraft 未接受操作，请先处理编辑器中的提示，确认工程完整且可读")
)

func (c *pcClient) request(method string, args any, result any) error {
	return c.requestWithin(method, args, result, 65*time.Second)
}

func (c *pcClient) requestWithin(method string, args, result any, timeout time.Duration) error {
	c.seq++
	if err := c.SetDeadline(time.Now().Add(timeout)); err != nil {
		return errConnection
	}
	if args == nil {
		args = struct{}{}
	}
	packet := map[string]any{"id": c.seq, "method": method, "params": args}
	if err := json.NewEncoder(c).Encode(packet); err != nil {
		return errConnection
	}
	if !c.scanner.Scan() {
		return errConnection
	}
	var reply struct {
		ID     int
		OK     bool
		Result json.RawMessage
	}
	if json.Unmarshal(c.scanner.Bytes(), &reply) != nil || reply.ID != c.seq {
		return errConnection
	}
	if !reply.OK {
		return errRejected
	}
	if result != nil && json.Unmarshal(reply.Result, result) != nil {
		return errConnection
	}
	return nil
}

func pcSecret() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func pcProof(token, side, client, server string) string {
	h := hmac.New(sha256.New, []byte(token))
	h.Write([]byte("photocraft-control-v1 " + side + "\n" + client + "\n" + server))
	return hex.EncodeToString(h.Sum(nil))
}

func validPCNonce(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func connectPC(port int, token string) (*pcClient, error) {
	return authenticatePC(port, token, 3*time.Second)
}

func authenticatePC(port int, token string, timeout time.Duration) (*pcClient, error) {
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), 500*time.Millisecond)
	if err != nil {
		return nil, errConnection
	}
	c := &pcClient{Conn: conn, scanner: bufio.NewScanner(conn)}
	c.scanner.Buffer(make([]byte, 4096), 8<<20)
	var challenge struct {
		ServerNonce, ServerProof string
	}
	nonce := pcSecret()
	if err := c.requestWithin("auth.challenge", map[string]string{"clientNonce": nonce}, &challenge, timeout); err != nil ||
		!validPCNonce(challenge.ServerNonce) || !hmac.Equal([]byte(challenge.ServerProof), []byte(pcProof(token, "server", nonce, challenge.ServerNonce))) {
		conn.Close()
		return nil, errAuth
	}
	var reply struct{ Authenticated bool }
	proof := pcProof(token, "client", nonce, challenge.ServerNonce)
	if err := c.requestWithin("auth", map[string]string{"proof": proof}, &reply, timeout); err != nil || !reply.Authenticated {
		conn.Close()
		return nil, errAuth
	}
	return c, nil
}

type pcDocument struct {
	Index  int
	Path   string
	Dirty  bool
	active bool // derived from the same session.inspect response as Path
}

const pcInspectTimeout = 4 * time.Second

// Query the live tab list on each operation: closing a document doesn't end
// the editor process, and document indexes change when tabs move or close.
func (c *pcClient) document(project string, timeout time.Duration) (*pcDocument, error) {
	var state struct {
		Active    *int
		Documents []struct {
			Index *int
			Path  *string
			Dirty *bool
		}
	}
	if err := c.requestWithin("engine.execute", map[string]string{"command": "session.inspect"}, &state, timeout); err != nil {
		return nil, err
	}
	if state.Documents == nil {
		return nil, errConnection
	}
	var match *pcDocument
	for i := range state.Documents {
		d := state.Documents[i]
		if d.Index == nil || *d.Index != i || d.Path == nil || !filepath.IsAbs(*d.Path) || d.Dirty == nil {
			return nil, errors.New("PhotoCraft 标签状态不完整，请核对工程后重试")
		}
		if samePCFile(*d.Path, project) {
			if match != nil {
				return nil, errors.New("此工程已在多个标签中打开，请先核对并关闭重复的标签")
			}
			match = &pcDocument{
				Index: i, Path: *d.Path, Dirty: *d.Dirty,
				active: state.Active != nil && *state.Active == i,
			}
		}
	}
	return match, nil
}
