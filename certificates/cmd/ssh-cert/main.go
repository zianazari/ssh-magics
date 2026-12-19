// Command ssh-cert is the client for the lab SSH CA.
//
//	ssh-cert login  -u alice [-ttl 1m] [-key ~/.ssh/id_ed25519]   get a user certificate
//	ssh-cert trust                                               trust the host CA in known_hosts
//	ssh-cert list                                                list issued certificates (admin)
//	ssh-cert revoke -serial N                                    revoke a certificate (admin)
//
// Settings come from the environment:
//
//	SSH_CA_URL       CA address              (default http://ssh-ca:8080)
//	SSH_CA_PASSWORD  password for login      (otherwise prompted)
//	SSH_CA_ADMIN_TOKEN  token for list/revoke
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
)

var caURL = strings.TrimRight(env("SSH_CA_URL", "http://ssh-ca:8080"), "/")

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "login":
		err = login(os.Args[2:])
	case "trust":
		err = trust(os.Args[2:])
	case "list":
		err = list()
	case "revoke":
		err = revoke(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ssh-cert:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  ssh-cert login  -u USER [-ttl 10m] [-key ~/.ssh/id_ed25519]
  ssh-cert trust  [-hosts '*']
  ssh-cert list
  ssh-cert revoke -serial N`)
	os.Exit(2)
}

// login creates a key pair if needed, sends the PUBLIC key to the CA and saves
// the returned certificate next to the private key as <key>-cert.pub, where
// ssh picks it up automatically.
func login(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	username := fs.String("u", "", "username at the CA")
	ttl := fs.String("ttl", "", "certificate lifetime, e.g. 1m (default: the CA's maximum)")
	keyPath := fs.String("key", filepath.Join(home(), ".ssh", "id_ed25519"), "private key path")
	fs.Parse(args)
	if *username == "" {
		return errors.New("-u is required")
	}

	pub, err := loadOrCreateKey(*keyPath)
	if err != nil {
		return err
	}

	password := os.Getenv("SSH_CA_PASSWORD")
	if password == "" {
		fmt.Fprintf(os.Stderr, "CA password for %s: ", *username)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		password = string(b)
	}

	var resp struct {
		Certificate string    `json:"certificate"`
		Serial      uint64    `json:"serial"`
		KeyID       string    `json:"key_id"`
		Principals  []string  `json:"principals"`
		ValidAfter  time.Time `json:"valid_after"`
		ValidBefore time.Time `json:"valid_before"`
	}
	err = call("POST", "/sign/user", "", map[string]string{
		"username":   *username,
		"password":   password,
		"public_key": string(ssh.MarshalAuthorizedKey(pub)),
		"ttl":        *ttl,
	}, &resp)
	if err != nil {
		return err
	}

	certPath := *keyPath + "-cert.pub"
	if err := os.WriteFile(certPath, []byte(resp.Certificate), 0o644); err != nil {
		return err
	}
	fmt.Printf("Certificate saved to %s\n", certPath)
	fmt.Printf("  serial:      %d\n", resp.Serial)
	fmt.Printf("  key id:      %s\n", resp.KeyID)
	fmt.Printf("  principals:  %s\n", strings.Join(resp.Principals, ", "))
	fmt.Printf("  valid until: %s (valid for %s)\n",
		resp.ValidBefore.Local().Format("15:04:05"), resp.ValidBefore.Sub(resp.ValidAfter))
	return nil
}

// trust adds the host CA to known_hosts, so every server with a host
// certificate from this CA is trusted without the "unknown host key" prompt.
func trust(args []string) error {
	fs := flag.NewFlagSet("trust", flag.ExitOnError)
	hosts := fs.String("hosts", "*", "host pattern the CA is trusted for")
	file := fs.String("known-hosts", filepath.Join(home(), ".ssh", "known_hosts"), "known_hosts file")
	fs.Parse(args)

	var caKey []byte
	if err := call("GET", "/ca/host.pub", "", nil, &caKey); err != nil {
		return err
	}
	line := fmt.Sprintf("@cert-authority %s %s", *hosts, strings.TrimSpace(string(caKey)))

	existing, _ := os.ReadFile(*file)
	if bytes.Contains(existing, []byte(line)) {
		fmt.Println("Host CA is already trusted in", *file)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(*file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(*file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := fmt.Fprintln(f, line); err != nil {
		return err
	}
	fmt.Printf("Added to %s:\n%s\n", *file, line)
	return nil
}

func list() error {
	var certs []struct {
		Serial      uint64    `json:"serial"`
		KeyID       string    `json:"key_id"`
		Principals  []string  `json:"principals"`
		ValidBefore time.Time `json:"valid_before"`
		Revoked     bool      `json:"revoked"`
	}
	if err := call("GET", "/certs", adminToken(), nil, &certs); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SERIAL\tKEY ID\tPRINCIPALS\tVALID UNTIL\tSTATUS")
	for _, c := range certs {
		status := "valid"
		switch {
		case c.Revoked:
			status = "REVOKED"
		case time.Now().After(c.ValidBefore):
			status = "expired"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", c.Serial, c.KeyID,
			strings.Join(c.Principals, ","), c.ValidBefore.Local().Format("15:04:05"), status)
	}
	return tw.Flush()
}

func revoke(args []string) error {
	fs := flag.NewFlagSet("revoke", flag.ExitOnError)
	serial := fs.Uint64("serial", 0, "serial of the certificate to revoke")
	fs.Parse(args)
	if *serial == 0 {
		return errors.New("-serial is required")
	}
	var resp struct {
		KeyID string `json:"key_id"`
	}
	if err := call("POST", "/revoke", adminToken(), map[string]uint64{"serial": *serial}, &resp); err != nil {
		return err
	}
	fmt.Printf("Revoked serial %d (%s). Servers pick up the new KRL within a few seconds.\n", *serial, resp.KeyID)
	return nil
}

// ---- helpers ----------------------------------------------------------------

func loadOrCreateKey(path string) (ssh.PublicKey, error) {
	if data, err := os.ReadFile(path + ".pub"); err == nil {
		pub, _, _, _, err := ssh.ParseAuthorizedKey(data)
		return pub, err
	}

	pubKey, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "ssh-cert")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	pub, err := ssh.NewPublicKey(pubKey)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path+".pub", ssh.MarshalAuthorizedKey(pub), 0o644); err != nil {
		return nil, err
	}
	fmt.Printf("Created a new key pair: %s (the private key never leaves this machine)\n", path)
	return pub, nil
}

// call sends a request to the CA. out is either *[]byte (raw body) or a
// pointer to a struct to decode JSON into.
func call(method, path, token string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, caURL+path, rd)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return fmt.Errorf("CA refused: %s", e.Error)
		}
		return fmt.Errorf("CA returned %s", res.Status)
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = data
		return nil
	}
	return json.Unmarshal(data, out)
}

func adminToken() string {
	t := os.Getenv("SSH_CA_ADMIN_TOKEN")
	if t == "" {
		fmt.Fprintln(os.Stderr, "ssh-cert: set SSH_CA_ADMIN_TOKEN")
		os.Exit(1)
	}
	return t
}

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
