package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

	"github.com/dualface/kander/v2/api"
)

func (s *Server) loadAdminToken() error {
	var record struct {
		Token string `json:"token"`
	}
	found, err := readJSON(s.data, api.AdminTokenFile, &record)
	if err != nil {
		return err
	}
	if !found {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		record.Token = hex.EncodeToString(b)
		if err := writeJSON(s.data, api.AdminTokenFile, record); err != nil {
			return err
		}
	}
	b, err := hex.DecodeString(record.Token)
	if err != nil || len(b) != 32 {
		return errors.New("server administration token is damaged")
	}
	s.adminToken = record.Token
	return nil
}

func (s *Server) adminRoutes(mux *routeTable) {
	mux.HandleFunc("GET /api/v1/server", s.authorizedAdmin(func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, http.StatusOK, api.ServerInfo{
			Version: s.version, PID: os.Getpid(), DataDir: s.data, LogPath: filepath.Join(s.data, "server.log"), Listen: s.listen,
			TTL: api.DurationOf(s.ttl), Renew: api.DurationOf(s.renew), StartedAt: s.startedAt, Projects: len(s.projectInfos()),
		})
	}))
	mux.HandleFunc("POST /api/v1/server/shutdown", s.authorizedAdmin(func(w http.ResponseWriter, r *http.Request) {
		if !s.administrator(r) {
			writeJSONResponse(w, http.StatusForbidden, api.Error{Code: api.CodeInvalidRequest, Message: "server shutdown refused"})
			return
		}
		writeJSONResponse(w, http.StatusAccepted, map[string]string{"status": "stopping"})
		s.shutdownCancel()
	}))
	mux.HandleFunc("POST /api/v1/server/import", s.domain(s.importRoute))
	mux.HandleFunc("POST /api/v1/server/gc", s.administratorFirst("server gc refused", s.domain(s.gcRoute)))
	mux.HandleFunc("GET "+api.ServerHooksRoute, s.administratorFirst("server hooks refused", s.authorizedAdmin(s.serverHooksListRoute)))
	mux.HandleFunc("GET "+api.ServerHookDeliveriesRoute, s.administratorFirst("server hooks refused", s.authorizedAdmin(s.serverHookDeliveriesRoute)))
	mux.HandleFunc("POST "+api.ServerHookRetryRoute, s.administratorFirst("server hooks refused", s.authorizedAdmin(s.serverHookRetryRoute)))
	mux.HandleFunc("POST "+api.ServerHookReloadRoute, s.administratorFirst("server hooks refused", s.authorizedAdmin(s.serverHookReloadRoute)))
}

func (s *Server) administratorFirst(refusal string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.administrator(r) {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			writeJSONResponse(w, http.StatusForbidden, api.Error{Code: api.CodeInvalidRequest, Message: refusal})
			return
		}
		fn(w, r)
	}
}

func (s *Server) authorizedAdmin(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.authorize(r); err != nil {
			writeJSONResponse(w, err.Status, err)
			return
		}
		fn(w, s.withAttribution(r))
	}
}

func (s *Server) administrator(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback() && subtle.ConstantTimeCompare([]byte(r.Header.Get(api.HeaderAdminToken)), []byte(s.adminToken)) == 1
}
