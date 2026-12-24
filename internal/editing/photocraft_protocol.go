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
	c.seq++
	if err := c.SetDeadline(time.Now().Add(65 * time.Second)); err != nil {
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
	if err := c.request("auth.challenge", map[string]string{"clientNonce": nonce}, &challenge); err != nil ||
		!validPCNonce(challenge.ServerNonce) || !hmac.Equal([]byte(challenge.ServerProof), []byte(pcProof(token, "server", nonce, challenge.ServerNonce))) {
		conn.Close()
		return nil, errAuth
	}
	var reply struct{ Authenticated bool }
	proof := pcProof(token, "client", nonce, challenge.ServerNonce)
	if err := c.request("auth", map[string]string{"proof": proof}, &reply); err != nil || !reply.Authenticated {
		conn.Close()
		return nil, errAuth
	}
	return c, nil
}

type pcDocument struct {
	Index int
	Path  string
	Dirty bool
}

// Query the live tab list on each operation: closing a document doesn't end
// the editor process, and document indexes change when tabs move or close.
func (c *pcClient) document(project string) (*pcDocument, error) {
	var state struct{ Documents []pcDocument }
	if err := c.request("engine.execute", map[string]string{"command": "session.inspect"}, &state); err != nil {
		return nil, err
	}
	if state.Documents == nil {
		return nil, errConnection
	}
	var match *pcDocument
	for i := range state.Documents {
		tab := &state.Documents[i]
		if tab.Path != "" && samePCFile(tab.Path, project) {
			if match != nil {
				return nil, errors.New("此工程已在多个标签中打开，请先核对并关闭重复的标签")
			}
			match = tab
		}
	}
	return match, nil
}
