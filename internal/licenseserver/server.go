package licenseserver

import (
	"crypto/ecdsa"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/markforge/markforge/internal/license"
)

// Options 是服务端启动参数。
type Options struct {
	AdminToken string            // 管理接口令牌，必填
	PrivateKey *ecdsa.PrivateKey // 签发私钥，必填
	Store      *Store            // 授权记录存储，必填
}

// Server 提供授权签发、查询、校验与吊销接口。
type Server struct {
	adminToken string
	priv       *ecdsa.PrivateKey
	store      *Store
	now        func() time.Time
}

// New 创建服务端。
func New(opts Options) (*Server, error) {
	if opts.PrivateKey == nil {
		return nil, errors.New("缺少签发私钥")
	}
	if opts.Store == nil {
		return nil, errors.New("缺少授权存储")
	}
	if strings.TrimSpace(opts.AdminToken) == "" {
		return nil, errors.New("缺少管理令牌")
	}
	return &Server{
		adminToken: strings.TrimSpace(opts.AdminToken),
		priv:       opts.PrivateKey,
		store:      opts.Store,
		now:        time.Now,
	}, nil
}

// Handler 返回 HTTP 处理器。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.route)
	return mux
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	switch {
	case (r.URL.Path == "/" || r.URL.Path == "/index.html") && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(adminPage))

	case r.URL.Path == "/api/health" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	case r.URL.Path == "/api/licenses":
		switch r.Method {
		case http.MethodPost:
			s.admin(s.issue)(w, r)
		case http.MethodGet:
			s.admin(s.list)(w, r)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "方法不支持")
		}

	// 校验接口是公开的：用户/支持人员可用它确认授权码状态。
	case r.URL.Path == "/api/licenses/verify" && r.Method == http.MethodPost:
		s.verify(w, r)

	case r.URL.Path == "/api/licenses/revoke" && r.Method == http.MethodPost:
		s.admin(s.revoke)(w, r)

	default:
		http.NotFound(w, r)
	}
}

func (s *Server) admin(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(s.adminToken)) != 1 {
			writeErr(w, http.StatusUnauthorized, "管理令牌无效")
			return
		}
		fn(w, r)
	}
}

type issueRequest struct {
	IssuedTo string   `json:"issuedTo"`
	Edition  string   `json:"edition"`
	Features []string `json:"features"`
	Days     int      `json:"days"` // 0 表示永久
	Machine  string   `json:"machine"`
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request) {
	var req issueRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.IssuedTo) == "" {
		writeErr(w, http.StatusBadRequest, "issuedTo 不能为空")
		return
	}
	if req.Days < 0 {
		writeErr(w, http.StatusBadRequest, "days 不能为负数")
		return
	}
	edition := strings.TrimSpace(req.Edition)
	if edition == "" {
		edition = "pro"
	}
	features := req.Features
	if len(features) == 0 {
		features = []string{license.FeatureDeploy}
	}

	lic := &license.License{
		ID:       newID(),
		Edition:  edition,
		Features: features,
		IssuedTo: req.IssuedTo,
		IssuedAt: s.now().UTC().Truncate(time.Second),
		Machine:  req.Machine,
	}
	if req.Days > 0 {
		lic.ExpiresAt = lic.IssuedAt.Add(time.Duration(req.Days) * 24 * time.Hour)
	}
	key, err := license.Sign(s.priv, lic)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "签发失败: "+err.Error())
		return
	}
	rec := &Record{License: *lic, Key: key, CreatedAt: s.now().UTC()}
	if err := s.store.Save(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存授权记录失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"record": rec})
}

func (s *Server) list(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"records": s.store.List()})
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      string `json:"id"`
		Revoked *bool  `json:"revoked"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeErr(w, http.StatusBadRequest, "id 不能为空")
		return
	}
	revoked := true
	if req.Revoked != nil {
		revoked = *req.Revoked
	}
	rec, err := s.store.SetRevoked(req.ID, revoked)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"record": rec})
}

type verifyResponse struct {
	Licensed bool             `json:"licensed"`
	Expired  bool             `json:"expired"`
	Revoked  bool             `json:"revoked"`
	Reason   string           `json:"reason"`
	License  *license.License `json:"license,omitempty"`
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pub := s.priv.PublicKey
	l, err := license.Verify(&pub, req.Key, s.now())
	resp := verifyResponse{License: l}
	switch {
	case errors.Is(err, license.ErrExpired):
		resp.Expired = true
		resp.Reason = "授权已过期"
	case err != nil:
		resp.Reason = err.Error()
	default:
		resp.Licensed = true
	}
	// 吊销记录只有服务端知道：离线客户端无法感知，这里的结论供支持/客服使用。
	if resp.Licensed && l != nil {
		if rec, ok := s.store.Get(l.ID); ok && rec.Revoked {
			resp.Licensed = false
			resp.Revoked = true
			resp.Reason = "授权已被吊销"
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func bearer(r *http.Request) string {
	if v := r.Header.Get("Authorization"); strings.HasPrefix(v, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(v, "Bearer "))
	}
	return strings.TrimSpace(r.Header.Get("X-Admin-Token"))
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	defer func() { _ = r.Body.Close() }()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		return errors.New("请求体不是合法 JSON")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
