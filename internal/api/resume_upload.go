// Browser upload checkpoints are scoped to an authenticated user, SSH session and immutable file identity.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Only acknowledge closed blocks. Never resume into a path supplied by a chunk request.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"termdeck/internal/auth"
	"termdeck/internal/session"
	"termdeck/internal/sftp"
	"termdeck/internal/transfer"
)

const resumeBlock int64 = 4 << 20
const resumeLifetime = 24 * time.Hour

var uploadIDPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type resumeFS interface {
	sftp.FileSystem
	OpenResume(string, int64) (io.WriteCloser, error)
}
type resumeMeta struct {
	SessionID      string `json:"sessionId"`
	RemotePath     string `json:"remotePath"`
	ClientUploadID string `json:"clientUploadId"`
	Size           int64  `json:"size"`
	Fingerprint    string `json:"fingerprint"`
}
type resumeStatus struct {
	resumeMeta
	UploadID     string `json:"uploadId"`
	Offset       int64  `json:"offset"`
	PrefixDigest string `json:"prefixDigest"`
	State        string `json:"state"`
}
type resumeJob struct {
	window int
	mu     sync.Mutex
	resumeStatus
	owner    auth.Principal
	revision string
	touched  time.Time
	fs       resumeFS
	part     string
	digest   hash.Hash
}
type resumeRegistry struct {
	mu      sync.Mutex
	jobs    map[string]*resumeJob
	workers chan struct{}
	// Allow an isolated filesystem in API tests.
	connect func(context.Context, string) (resumeFS, error)
}

func (s *Server) startUploads() {
	m := &s.uploads
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs != nil {
		return
	}
	m.jobs = make(map[string]*resumeJob)
	m.workers = make(chan struct{}, 8)
	if m.connect == nil {
		m.connect = func(ctx context.Context, id string) (resumeFS, error) { return s.files.remote.Client(ctx, id) }
	}
	go func() {
		tick := time.NewTicker(5 * time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case now := <-tick.C:
				s.expireUploads(now, false)
			}
		}
	}()
}

func (m *resumeRegistry) snapshot() []*resumeJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*resumeJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, j)
	}
	return out
}
func missingPart(err error) bool { status, _ := sftp.ErrorCode(err); return status == 404 }
func (j *resumeJob) discard() error {
	if j.part != "" {
		if err := j.fs.Remove(j.part, false); err != nil && !missingPart(err) {
			return err
		}
		j.part = ""
	}
	j.State = "canceled"
	return nil
}
func (s *Server) expireUploads(now time.Time, closing bool) {
	m := &s.uploads
	for _, j := range m.snapshot() {
		if closing {
			j.mu.Lock()
		} else if !j.mu.TryLock() {
			continue
		}
		if closing || now.Sub(j.touched) >= resumeLifetime {
			err := j.discard()
			// A worker can lose its SSH connection while paused. Retry cleanup
			// only with the original principal and unchanged session definition.
			if err != nil && !closing {
				ctx, cancel := context.WithTimeout(auth.WithPrincipal(s.ctx, j.owner), 10*time.Second)
				cleanable := false
				if target, e := s.sessions.Get(ctx, j.SessionID); e == nil && target.UpdatedAt == j.revision {
					cleanable = true
					if fs, e := m.connect(ctx, j.SessionID); e == nil {
						j.fs = fs
						err = j.discard()
					}
				}
				cancel()
				if !cleanable {
					// Session was edited or deleted. A new connection must not delete a
					// staging path on a different host; drop the stale record instead.
					err = nil
				}
			}
			if err == nil || closing {
				m.mu.Lock()
				delete(m.jobs, j.UploadID)
				m.mu.Unlock()
			}
		}
		j.mu.Unlock()
	}
}

func (m *resumeRegistry) lookup(owner auth.Principal, id string, init *resumeMeta, revision string, window int) (*resumeJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id != "" {
		j := m.jobs[id]
		if j == nil || j.owner.ID != owner.ID {
			return nil, session.ErrNotFound
		}
		return j, nil
	}
	if init == nil {
		return nil, sftp.ErrInvalid
	}
	for _, j := range m.jobs {
		if j.owner.ID == owner.ID && j.ClientUploadID == init.ClientUploadID {
			return j, nil
		}
	}
	if len(m.jobs) >= 4096 {
		return nil, sftp.ErrConflict
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	id = hex.EncodeToString(random[:])
	j := &resumeJob{window: window, owner: owner, revision: revision, digest: sha256.New(), touched: time.Now(), resumeStatus: resumeStatus{resumeMeta: *init, UploadID: id, State: "paused"}}
	j.PrefixDigest = hex.EncodeToString(j.digest.Sum(nil))
	m.jobs[id] = j
	return j, nil
}

func (s *Server) handleResumableUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	op := q.Get("resume")
	owner, ok := auth.FromContext(r.Context())
	if !ok || owner.ID == "" {
		apiError(w, auth.ErrForbidden)
		return
	}
	s.startUploads()
	m := &s.uploads
	if op == "list" {
		if !method(w, r, "GET") {
			return
		}
		target, err := s.sessions.Get(r.Context(), q.Get("sessionId"))
		if err != nil {
			apiError(w, err)
			return
		}
		items := []resumeStatus{}
		for _, j := range m.snapshot() {
			if j.owner.ID != owner.ID || j.SessionID != target.ID {
				continue
			}
			j.mu.Lock()
			if j.part != "" && time.Since(j.touched) < resumeLifetime {
				items = append(items, j.resumeStatus)
			}
			j.mu.Unlock()
		}
		writeJSON(w, 200, map[string]any{"uploads": items})
		return
	}
	if !method(w, r, "POST") {
		return
	}
	id := q.Get("uploadId")
	var init *resumeMeta
	var window int
	var revision string
	var offset int64
	switch op {
	case "init":
		in := struct {
			resumeMeta
			UploadID string `json:"uploadId"`
		}{resumeMeta: resumeMeta{Size: -1}}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if !decode(w, r, &in) {
			return
		}
		clean, err := sftp.Normalize(in.RemotePath)
		_, hexErr := hex.DecodeString(in.Fingerprint)
		if err != nil || clean == "/" || len(clean) > 4096 || in.Size < 0 || !uploadIDPattern.MatchString(in.ClientUploadID) || len(in.Fingerprint) != 64 || hexErr != nil || strings.ToLower(in.Fingerprint) != in.Fingerprint {
			fileError(w, sftp.ErrInvalid)
			return
		}
		in.RemotePath = clean
		target, err := s.sessions.Get(r.Context(), in.SessionID)
		if err != nil {
			apiError(w, err)
			return
		}
		if target.Protocol != "" && target.Protocol != "ssh" {
			apiError(w, session.ErrInvalid)
			return
		}
		revision = target.UpdatedAt
		prefs, err := s.quick.Preferences(r.Context())
		if err != nil {
			quickError(w, err)
			return
		}
		window = transfer.TransferTuning(prefs, "upload").Window
		init = &in.resumeMeta
		id = in.UploadID
	case "chunk":
		n, err := strconv.ParseUint(q.Get("offset"), 10, 63)
		if err != nil {
			fileError(w, sftp.ErrInvalid)
			return
		}
		offset = int64(n)
	case "pause", "cancel":
	default:
		fileError(w, sftp.ErrInvalid)
		return
	}
	j, err := m.lookup(owner, id, init, revision, window)
	if err != nil {
		fileError(w, err)
		return
	}
	if init != nil && *init != j.resumeMeta {
		writeErr(w, 409, "conflict", "文件或目标与原上传不一致")
		return
	}
	target, err := s.sessions.Get(r.Context(), j.SessionID)
	if err != nil {
		apiError(w, err)
		return
	}
	revisionChanged := j.revision != target.UpdatedAt
	if revisionChanged && op != "pause" && op != "cancel" {
		writeErr(w, 409, "conflict", "会话配置已变更")
		return
	}
	var data []byte
	if op == "chunk" || op == "init" {
		select {
		case m.workers <- struct{}{}:
			defer func() { <-m.workers }()
		default:
			writeErr(w, 429, "busy", "正在处理其他上传")
			return
		}
	}
	if op == "chunk" {
		if offset > j.Size || offset%resumeBlock != 0 || (offset == j.Size && offset != 0) {
			fileError(w, sftp.ErrConflict)
			return
		}
		length := min(resumeBlock, j.Size-offset)
		if r.ContentLength >= 0 && r.ContentLength != length {
			fileError(w, sftp.ErrInvalid)
			return
		}
		data = make([]byte, length)
		if _, err = io.ReadFull(r.Body, data); err != nil {
			fileError(w, sftp.ErrInvalid)
			return
		}
		var extra [1]byte
		if n, e := io.ReadFull(r.Body, extra[:]); n != 0 || e != io.EOF {
			fileError(w, sftp.ErrInvalid)
			return
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if time.Since(j.touched) >= resumeLifetime || j.State == "canceled" {
		apiError(w, session.ErrNotFound)
		return
	}
	if j.State == "done" {
		if op == "cancel" {
			fileError(w, sftp.ErrConflict)
			return
		}
		writeJSON(w, 200, j.resumeStatus)
		return
	}
	if op == "pause" {
		j.State = "paused"
		j.touched = time.Now()
		writeJSON(w, 200, j.resumeStatus)
		return
	}
	if op == "chunk" && (j.State != "running" || offset != j.Offset) {
		writeErr(w, 409, "conflict", "上传状态或偏移量已改变，请重新确认续传位置")
		return
	}
	if op == "init" || op == "cancel" {
		if err = s.fileAudit(r, "transfer.upload."+op, j.SessionID); err != nil {
			apiError(w, err)
			return
		}
	}
	if revisionChanged && op == "cancel" {
		// Never reconnect with edited session details. Try the existing connection once,
		// then release the record even if the old host is already unreachable.
		if j.fs != nil {
			_ = j.discard()
		}
		j.part = ""
		j.State = "canceled"
		j.touched = time.Now()
		writeJSON(w, 200, j.resumeStatus)
		return
	}
	fs, err := m.connect(r.Context(), j.SessionID)
	if err != nil {
		fileError(w, err)
		return
	}
	previous := j.fs
	j.fs = fs
	if op == "init" && j.part == "" {
		s.files.transfers.CleanStaging(r.Context(), path.Dir(j.RemotePath), fs)
	}
	switch op {
	case "init":
		err = j.start(r.Context())
	case "cancel":
		err = j.discard()
	case "chunk":
		if previous != fs {
			err = sftp.ErrConflict
		} else {
			err = j.writeBlock(r.Context(), data)
		}
	}
	if err != nil {
		j.State = "paused"
		fileError(w, err)
		return
	}
	j.touched = time.Now()
	writeJSON(w, 200, j.resumeStatus)
}

func (j *resumeJob) start(ctx context.Context) error {
	if _, err := j.fs.Stat(j.RemotePath); err == nil {
		return sftp.ErrConflict
	} else if !missingPart(err) {
		return err
	}
	if j.part == "" {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		part := path.Join(path.Dir(j.RemotePath), ".termdeck-"+hex.EncodeToString(b[:])+".part")
		f, err := j.fs.Create(part, false)
		if err != nil {
			return err
		}
		j.part = part
		if err = f.Close(); err != nil {
			return err
		}
	} else {
		if err := j.verifyPrefix(ctx); err != nil {
			return err
		}
	}
	j.State = "running"
	return nil
}

// Validate both extent and content before trusting an interrupted stage. Extra
// bytes from an unacknowledged write are discarded when the next block opens.
func (j *resumeJob) verifyPrefix(ctx context.Context) error {
	fi, err := j.fs.Stat(j.part)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() < j.Offset || fi.Size()-j.Offset > min(resumeBlock, j.Size-j.Offset) {
		return sftp.ErrConflict
	}
	if j.Offset == 0 {
		return nil
	}
	f, err := j.fs.Open(j.part)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	block := sha256.New()
	for left := j.Offset; left > 0; left -= resumeBlock {
		if err := ctx.Err(); err != nil {
			return err
		}
		block.Reset()
		if _, err := io.CopyN(block, f, min(left, resumeBlock)); err != nil {
			return err
		}
		h.Write(block.Sum(nil))
	}
	if !bytes.Equal(h.Sum(nil), j.digest.Sum(nil)) {
		return sftp.ErrConflict
	}
	return nil
}

func (j *resumeJob) writeBlock(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := j.fs.OpenResume(j.part, j.Offset)
	if err != nil {
		return err
	}
	// Keep HTTP block digests and acknowledgements independent of SFTP writes.
	n := 0
	for {
		part := data[n:]
		if j.window > 0 && len(part) > j.window {
			part = part[:j.window]
		}
		var written int
		written, err = f.Write(part)
		n += written
		if err != nil || written != len(part) || n == len(data) {
			break
		}
		if err = ctx.Err(); err != nil {
			break
		}
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	end := j.Offset + int64(n)
	if end == j.Size {
		fi, err := j.fs.Stat(j.part)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() || fi.Size() != end {
			return sftp.ErrConflict
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := j.fs.Rename(j.part, j.RemotePath); err != nil {
			return err
		}
		j.part = ""
		j.State = "done"
	}
	digest := sha256.Sum256(data)
	j.digest.Write(digest[:])
	j.PrefixDigest = hex.EncodeToString(j.digest.Sum(nil))
	j.Offset = end
	return nil
}
