// Command ssh-ca is a small SSH Certificate Authority for the lab.
//
// It signs short-lived user certificates, signs host certificates for
// servers, and publishes a Key Revocation List (KRL) of revoked serials.
//
// Endpoints:
//
//	GET  /health        liveness check
//	GET  /ca/user.pub   user CA public key  (servers: TrustedUserCAKeys)
//	GET  /ca/host.pub   host CA public key  (clients: @cert-authority in known_hosts)
//	POST /sign/user     sign a user's public key (username + password)
//	POST /sign/host     sign a server's host key (host enrollment token)
//	GET  /krl           current KRL           (servers: RevokedKeys)
//	GET  /certs         list issued user certificates   (admin token)
//	POST /revoke        revoke a user certificate by serial (admin token)
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type user struct {
	Password   string   `json:"password"`
	Principals []string `json:"principals"`
	// MaxTTL optionally overrides USER_CERT_MAX_TTL for this user, e.g. "5m".
	MaxTTL string `json:"max_ttl,omitempty"`

	maxTTL time.Duration // MaxTTL parsed, or the global limit
}

type issuedCert struct {
	Serial      uint64    `json:"serial"`
	KeyID       string    `json:"key_id"`
	Username    string    `json:"username"`
	Principals  []string  `json:"principals"`
	ValidAfter  time.Time `json:"valid_after"`
	ValidBefore time.Time `json:"valid_before"`
	Revoked     bool      `json:"revoked"`
}

// state is persisted to disk so serials keep growing across restarts.
type state struct {
	NextSerial uint64       `json:"next_serial"`
	KRLVersion uint64       `json:"krl_version"`
	Issued     []issuedCert `json:"issued"`
}

type server struct {
	mu         sync.Mutex
	dataDir    string
	userCA     ssh.Signer
	hostCA     ssh.Signer
	users      map[string]user
	st         state
	maxUserTTL time.Duration
	hostTTL    time.Duration
	adminToken string
	hostToken  string
}

func main() {
	addr := env("LISTEN_ADDR", ":8080")
	dataDir := env("DATA_DIR", "/data")
	usersFile := env("USERS_FILE", "/etc/ssh-ca/users.json")

	maxTTL, err := parseTTL(env("USER_CERT_MAX_TTL", "10m"))
	if err != nil {
		log.Fatalf("USER_CERT_MAX_TTL: %v", err)
	}
	hostTTL, err := parseTTL(env("HOST_CERT_TTL", "720h"))
	if err != nil {
		log.Fatalf("HOST_CERT_TTL: %v", err)
	}

	s := &server{
		dataDir:    dataDir,
		maxUserTTL: maxTTL,
		hostTTL:    hostTTL,
		adminToken: mustEnv("ADMIN_TOKEN"),
		hostToken:  mustEnv("HOST_ENROLL_TOKEN"),
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	if s.userCA, err = loadOrCreateKey(filepath.Join(dataDir, "ca_user_signing_key")); err != nil {
		log.Fatal(err)
	}
	if s.hostCA, err = loadOrCreateKey(filepath.Join(dataDir, "ca_host_signing_key")); err != nil {
		log.Fatal(err)
	}
	if err := s.loadUsers(usersFile); err != nil {
		log.Fatal(err)
	}
	if err := s.loadState(); err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /ca/user.pub", s.publicKey(s.userCA))
	mux.HandleFunc("GET /ca/host.pub", s.publicKey(s.hostCA))
	mux.HandleFunc("POST /sign/user", s.signUser)
	mux.HandleFunc("POST /sign/host", s.signHost)
	mux.HandleFunc("GET /krl", s.krl)
	mux.HandleFunc("GET /certs", s.admin(s.listCerts))
	mux.HandleFunc("POST /revoke", s.admin(s.revoke))

	log.Printf("ssh-ca listening on %s (user cert max TTL %s)", addr, maxTTL)
	log.Printf("user CA: %s", ssh.FingerprintSHA256(s.userCA.PublicKey()))
	log.Printf("host CA: %s", ssh.FingerprintSHA256(s.hostCA.PublicKey()))
	log.Fatal(http.ListenAndServe(addr, mux))
}

// ---- handlers ---------------------------------------------------------------

func (s *server) publicKey(signer ssh.Signer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write(ssh.MarshalAuthorizedKey(signer.PublicKey()))
	}
}

type signUserRequest struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	PublicKey string `json:"public_key"`
	TTL       string `json:"ttl"` // optional, e.g. "1m"; never more than the max
}

type signUserResponse struct {
	Certificate string    `json:"certificate"`
	Serial      uint64    `json:"serial"`
	KeyID       string    `json:"key_id"`
	Principals  []string  `json:"principals"`
	ValidAfter  time.Time `json:"valid_after"`
	ValidBefore time.Time `json:"valid_before"`
}

func (s *server) signUser(w http.ResponseWriter, r *http.Request) {
	var req signUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	// 1. Who are you? (In production: SSO / OIDC / MFA instead of a password.)
	u, ok := s.users[req.Username]
	if !ok || subtle.ConstantTimeCompare([]byte(u.Password), []byte(req.Password)) != 1 {
		log.Printf("DENY  sign/user username=%q from=%s: bad credentials", req.Username, r.RemoteAddr)
		httpError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}

	// 2. What key should the certificate be for?
	pub, err := parsePlainPublicKey(req.PublicKey)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}

	// 3. For how long? The CA decides, not the user: a user may ask for a
	//    shorter certificate, never a longer one.
	ttl := u.maxTTL
	if req.TTL != "" {
		if ttl, err = parseTTL(req.TTL); err != nil {
			httpError(w, http.StatusBadRequest, "invalid ttl")
			return
		}
		if ttl > u.maxTTL {
			httpError(w, http.StatusBadRequest, fmt.Sprintf(
				"ttl %s is longer than the allowed maximum %s for %s", ttl, u.maxTTL, req.Username))
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	serial := s.st.NextSerial
	now := time.Now().UTC().Truncate(time.Second)
	keyID := fmt.Sprintf("%s@ssh-ca#%d", req.Username, serial)
	cert := &ssh.Certificate{
		Key:             pub,
		Serial:          serial,
		CertType:        ssh.UserCert,
		KeyId:           keyID,
		ValidPrincipals: u.Principals,
		ValidAfter:      uint64(now.Unix()),
		ValidBefore:     uint64(now.Add(ttl).Unix()),
		Permissions: ssh.Permissions{
			// Only what is needed: a terminal and port forwarding.
			// No agent forwarding, no X11, no ~/.ssh/rc.
			Extensions: map[string]string{
				"permit-pty":             "",
				"permit-port-forwarding": "",
			},
		},
	}
	if err := cert.SignCert(rand.Reader, s.userCA); err != nil {
		httpError(w, http.StatusInternalServerError, "signing failed")
		return
	}

	s.st.NextSerial++
	s.st.Issued = append(s.st.Issued, issuedCert{
		Serial: serial, KeyID: keyID, Username: req.Username, Principals: u.Principals,
		ValidAfter: now, ValidBefore: now.Add(ttl),
	})
	if err := s.saveState(); err != nil {
		httpError(w, http.StatusInternalServerError, "saving state failed")
		return
	}

	log.Printf("ISSUE user cert serial=%d id=%q principals=%v valid=%s key=%s",
		serial, keyID, u.Principals, ttl, ssh.FingerprintSHA256(pub))
	writeJSON(w, signUserResponse{
		Certificate: string(ssh.MarshalAuthorizedKey(cert)),
		Serial:      serial,
		KeyID:       keyID,
		Principals:  u.Principals,
		ValidAfter:  now,
		ValidBefore: now.Add(ttl),
	})
}

type signHostRequest struct {
	PublicKey string   `json:"public_key"`
	Hostnames []string `json:"hostnames"`
}

// signHost returns the host certificate as plain text, ready to be saved as
// /etc/ssh/ssh_host_ed25519_key-cert.pub.
func (s *server) signHost(w http.ResponseWriter, r *http.Request) {
	if !bearer(r, s.hostToken) {
		httpError(w, http.StatusUnauthorized, "invalid host enrollment token")
		return
	}
	var req signHostRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Hostnames) == 0 {
		httpError(w, http.StatusBadRequest, "need public_key and hostnames")
		return
	}
	pub, err := parsePlainPublicKey(req.PublicKey)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	serial := s.st.NextSerial
	now := time.Now().UTC().Truncate(time.Second)
	cert := &ssh.Certificate{
		Key:             pub,
		Serial:          serial,
		CertType:        ssh.HostCert,
		KeyId:           fmt.Sprintf("host:%s#%d", req.Hostnames[0], serial),
		ValidPrincipals: req.Hostnames,
		ValidAfter:      uint64(now.Add(-5 * time.Minute).Unix()),
		ValidBefore:     uint64(now.Add(s.hostTTL).Unix()),
	}
	if err := cert.SignCert(rand.Reader, s.hostCA); err != nil {
		httpError(w, http.StatusInternalServerError, "signing failed")
		return
	}
	s.st.NextSerial++
	if err := s.saveState(); err != nil {
		httpError(w, http.StatusInternalServerError, "saving state failed")
		return
	}

	log.Printf("ISSUE host cert serial=%d hostnames=%v valid=%s", serial, req.Hostnames, s.hostTTL)
	w.Header().Set("Content-Type", "text/plain")
	w.Write(ssh.MarshalAuthorizedKey(cert))
}

func (s *server) krl(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var serials []uint64
	for _, c := range s.st.Issued {
		if c.Revoked {
			serials = append(serials, c.Serial)
		}
	}
	version := s.st.KRLVersion
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(buildKRL(s.userCA.PublicKey(), serials, version, time.Now()))
}

func (s *server) listCerts(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, s.st.Issued)
}

func (s *server) revoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Serial uint64 `json:"serial"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.st.Issued {
		c := &s.st.Issued[i]
		if c.Serial != req.Serial {
			continue
		}
		if !c.Revoked {
			c.Revoked = true
			s.st.KRLVersion++
			if err := s.saveState(); err != nil {
				httpError(w, http.StatusInternalServerError, "saving state failed")
				return
			}
			log.Printf("REVOKE user cert serial=%d id=%q", c.Serial, c.KeyID)
		}
		writeJSON(w, c)
		return
	}
	httpError(w, http.StatusNotFound, "no user certificate with that serial")
}

func (s *server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !bearer(r, s.adminToken) {
			httpError(w, http.StatusUnauthorized, "invalid admin token")
			return
		}
		next(w, r)
	}
}

// ---- storage ----------------------------------------------------------------

// loadOrCreateKey loads an Ed25519 CA private key, creating it on first start.
func loadOrCreateKey(path string) (ssh.Signer, error) {
	if data, err := os.ReadFile(path); err == nil {
		return ssh.ParsePrivateKey(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path+".pub", ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o644); err != nil {
		return nil, err
	}
	log.Printf("created new CA key %s", path)
	return signer, nil
}

func (s *server) loadUsers(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.users); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	names := make([]string, 0, len(s.users))
	for n, u := range s.users {
		u.maxTTL = s.maxUserTTL
		if u.MaxTTL != "" {
			if u.maxTTL, err = parseTTL(u.MaxTTL); err != nil {
				return fmt.Errorf("%s: user %q: max_ttl: %w", path, n, err)
			}
		}
		s.users[n] = u
		names = append(names, fmt.Sprintf("%s (max %s)", n, u.maxTTL))
	}
	sort.Strings(names)
	log.Printf("loaded users: %s", strings.Join(names, ", "))
	return nil
}

func (s *server) statePath() string { return filepath.Join(s.dataDir, "state.json") }

func (s *server) loadState() error {
	s.st = state{NextSerial: 1, KRLVersion: 1}
	data, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return json.Unmarshal(data, &s.st)
}

// saveState must be called with s.mu held.
func (s *server) saveState() error {
	data, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

// ---- helpers ----------------------------------------------------------------

func parsePlainPublicKey(text string) (ssh.PublicKey, error) {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil {
		return nil, errors.New("public_key is not a valid OpenSSH public key")
	}
	if _, isCert := pub.(*ssh.Certificate); isCert {
		return nil, errors.New("public_key must be a plain key, not a certificate")
	}
	return pub, nil
}

// parseTTL parses a Go duration such as "90s", "10m" or "8h" and rejects
// zero and negative values.
func parseTTL(v string) (time.Duration, error) {
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("%q must be positive", v)
	}
	return d, nil
}

func bearer(r *http.Request, token string) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("%s must be set", key)
	}
	return v
}
