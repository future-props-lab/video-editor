// Package segmenthandoff calls only Visual's published connection contract.
// It owns no Visual database, account session or shared storage path.
package segmenthandoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/video-editor/internal/exporting"
	"github.com/google/uuid"
)

type Client struct {
	Root, Origin string
	mu           sync.Mutex
	HTTP         *http.Client
}
type Scope struct {
	Purpose  string   `json:"purpose"`
	Projects []string `json:"project_ids"`
	AllowNew bool     `json:"allow_new"`
}
type Target struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
}
type Targets struct {
	Items     []Target `json:"items"`
	Connected bool     `json:"connected"`
	AllowNew  bool     `json:"allowNew"`
}

func New(root, origin string) (*Client, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	return &Client{Root: root, Origin: origin, HTTP: &http.Client{Transport: &http.Transport{Proxy: nil, MaxConnsPerHost: 2, ResponseHeaderTimeout: 30 * time.Second}, Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func denied() error {
	return fault.New(403, "visual_connection_required", "请在视觉账号批准范围连接，并在剪辑中连接")
}
func unavailable() error {
	return fault.New(503, "visual_connection_unavailable", "视觉工坊暂不可用，请检查连接或核对交接状态")
}
func (c *Client) path(owner, id string) string {
	sum := sha256.Sum256([]byte(owner + ":" + id))
	return filepath.Join(c.Root, ".go-video-visual-"+hex.EncodeToString(sum[:])+".json")
}
func localOrigin(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Scheme != "http" || u.Port() == "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
func scope(raw []byte) (Scope, error) {
	var s Scope
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var extra any
	if d.Decode(&s) != nil || d.Decode(&extra) != io.EOF || s.Purpose != "video.segment-handoff" || s.Projects == nil || len(s.Projects) > 100 || (len(s.Projects) == 0 && !s.AllowNew) {
		return s, denied()
	}
	seen := map[string]bool{}
	for _, id := range s.Projects {
		if id == "" || strings.ContainsAny(id, "/\\\x00") || seen[id] {
			return s, denied()
		}
		seen[id] = true
	}
	return s, nil
}
func (c *Client) validate(owner string, r apphost.ConnectionReceipt) error {
	u, e := uuid.Parse(r.ID)
	if e != nil || u.String() != r.ID || !localOrigin(r.Endpoint) || r.Endpoint == c.Origin || r.Application != "dsh-visual-workshop" || r.SourceApplication != "dsh-video-editor" || r.SourceAccount != owner || r.SourceOrigin != c.Origin || r.Expires <= time.Now().Unix() || !strings.HasPrefix(r.Credential, r.ID+".") || len(r.Credential) != len(r.ID)+44 {
		return denied()
	}
	_, e = scope(r.Scope)
	return e
}
func (c *Client) read(owner, id string) (apphost.ConnectionReceipt, error) {
	var r apphost.ConnectionReceipt
	if id == "" {
		raw, e := privatefile.Read(c.path(owner, "active"), 1024)
		if e != nil {
			return r, denied()
		}
		id = string(raw)
	}
	raw, e := privatefile.Read(c.path(owner, id), 64<<10)
	if e != nil || json.Unmarshal(raw, &r) != nil || r.ID != id {
		return r, denied()
	}
	return r, c.validate(owner, r)
}

// Import is an explicit source-account action. It retains a scope token only.
func (c *Client) Import(ctx context.Context, owner string, r apphost.ConnectionReceipt, fresh func(context.Context) error) error {
	if e := c.validate(owner, r); e != nil {
		return e
	}
	if fresh == nil {
		return denied()
	}
	if e := fresh(ctx); e != nil {
		return e
	}
	var result json.RawMessage
	if e := c.call(ctx, r, "GET", "/_internal/v1/video-segment-targets", nil, 0, nil, &result); e != nil {
		return e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, _ := json.Marshal(r)
	if prior, e := privatefile.Read(c.path(owner, r.ID), 64<<10); e == nil && !bytes.Equal(prior, raw) {
		return denied()
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	if e := fresh(ctx); e != nil {
		return e
	}
	if e := privatefile.Write(c.path(owner, r.ID), raw); e != nil {
		return e
	}
	return privatefile.Write(c.path(owner, "active"), []byte(r.ID))
}
func (c *Client) List(ctx context.Context, owner string) (Targets, error) {
	out := Targets{Items: []Target{}}
	r, e := c.read(owner, "")
	if e != nil {
		return out, nil
	}
	var result struct {
		Items []struct {
			ID    string `json:"project_id"`
			Title string `json:"title"`
		}
	}
	if e = c.call(ctx, r, "GET", "/_internal/v1/video-segment-targets", nil, 0, nil, &result); e != nil {
		return out, e
	}
	s, _ := scope(r.Scope)
	out.Connected = true
	out.AllowNew = s.AllowNew
	for _, p := range result.Items {
		if !slices.Contains(s.Projects, p.ID) {
			return Targets{}, denied()
		}
		out.Items = append(out.Items, Target{p.ID, p.Title, "canvas"})
	}
	return out, nil
}
func (c *Client) Plan(ctx context.Context, owner string, raw json.RawMessage, fresh func(context.Context) error) (exporting.SegmentDestination, error) {
	var out exporting.SegmentDestination
	r, e := c.read(owner, "")
	if e != nil {
		return out, e
	}
	var in struct {
		Project *string `json:"projectId"`
		Title   *string `json:"newProjectTitle"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || (in.Project == nil) == (in.Title == nil) {
		return out, denied()
	}
	s, _ := scope(r.Scope)
	if fresh == nil {
		return out, denied()
	}
	if e = fresh(ctx); e != nil {
		return out, e
	}
	out.Connection = r.ID
	if in.Title != nil {
		if !s.AllowNew {
			return out, denied()
		}
		var confirmed json.RawMessage
		if e = c.call(ctx, r, "GET", "/_internal/v1/video-segment-targets", nil, 0, nil, &confirmed); e != nil {
			return out, e
		}
		out.Target = protocol.SegmentTarget{Project: uuid.NewString(), NewTitle: in.Title}
	} else {
		if !slices.Contains(s.Projects, *in.Project) {
			return out, denied()
		}
		var target struct {
			ID       string `json:"project_id"`
			Revision int64  `json:"revision"`
		}
		if e = c.call(ctx, r, "GET", "/_internal/v1/video-segment-targets/"+url.PathEscape(*in.Project), nil, 0, nil, &target); e != nil {
			return out, e
		}
		if target.ID != *in.Project {
			return out, denied()
		}
		out.Target = protocol.SegmentTarget{Project: target.ID, Expected: &target.Revision}
	}
	if e = out.Target.Validate(); e != nil {
		return out, e
	}
	return out, fresh(ctx)
}
func (c *Client) call(ctx context.Context, r apphost.ConnectionReceipt, method, path string, body io.Reader, size int64, headers map[string]string, out any) error {
	req, e := http.NewRequestWithContext(ctx, method, r.Endpoint+path, body)
	if e != nil {
		return unavailable()
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+r.Credential)
	req.Header.Set("X-FPL-Source-Account", r.SourceAccount)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	response, e := c.HTTP.Do(req)
	if e != nil {
		return unavailable()
	}
	defer response.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return unavailable()
	}
	if response.StatusCode != 200 {
		var p struct {
			Code string `json:"code"`
		}
		json.Unmarshal(raw, &p)
		if response.StatusCode == 403 || response.StatusCode == 404 || response.StatusCode == 409 || response.StatusCode == 422 {
			return fault.New(response.StatusCode, p.Code, "视觉目标或原交接拒绝当前请求")
		}
		return unavailable()
	}
	if json.Unmarshal(raw, out) != nil {
		return unavailable()
	}
	return nil
}
func (c *Client) Operation(ctx context.Context, owner, connection string, s protocol.SegmentHandoff, operation string) (exporting.SegmentHandoffReceipt, error) {
	var out exporting.SegmentHandoffReceipt
	if operation != "prepare" && operation != "commit" && operation != "abort" && operation != "status" {
		return out, denied()
	}
	r, e := c.read(owner, connection)
	if e != nil {
		return out, e
	}
	digest, e := s.Digest()
	if e != nil {
		return out, e
	}
	raw, _ := json.Marshal(s)
	e = c.call(ctx, r, "POST", "/_internal/v1/video-segment-handoffs/"+s.Task+"/"+digest+"/"+operation, bytes.NewReader(raw), int64(len(raw)), map[string]string{"Content-Type": "application/json"}, &out)
	return out, e
}
func (c *Client) Stage(ctx context.Context, owner, connection string, s protocol.SegmentHandoff, m protocol.SegmentManifest, index int, file *os.File, fresh func(context.Context) error) error {
	r, e := c.read(owner, connection)
	if e != nil {
		return e
	}
	if fresh == nil {
		return denied()
	}
	if e = fresh(ctx); e != nil {
		return e
	}
	digest, e := s.Digest()
	if e != nil {
		return e
	}
	scopeJSON, _ := json.Marshal(s)
	manifestJSON, _ := json.Marshal(m)
	var out json.RawMessage
	e = c.call(ctx, r, "POST", "/_internal/v1/visual-segment-handoffs/"+s.Task+"/"+digest+"/files/"+strconv.Itoa(index), guarded{ctx: ctx, input: io.NewSectionReader(file, 0, m.Files[index].Bytes), fresh: fresh}, m.Files[index].Bytes, map[string]string{"Content-Type": "video/mp4", "X-FPL-Segment-Scope": base64.RawURLEncoding.EncodeToString(scopeJSON), "X-FPL-Segment-Manifest": base64.RawURLEncoding.EncodeToString(manifestJSON)}, &out)
	return e
}

type guarded struct {
	ctx   context.Context
	input io.Reader
	fresh func(context.Context) error
}

func (g guarded) Read(p []byte) (int, error) {
	if e := g.fresh(g.ctx); e != nil {
		return 0, e
	}
	return g.input.Read(p)
}
