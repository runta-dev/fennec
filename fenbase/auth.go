package fenbase

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

const iterations = 100000

type Verifier struct {
	Salt       string `json:"salt"`
	Iterations int    `json:"iterations"`
	StoredKey  string `json:"stored_key"`
	ServerKey  string `json:"server_key"`
}

func randomToken() string {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(value)
}

func keyed(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}

func NewVerifier(password string) (Verifier, error) {
	if len(password) < 12 || len(password) > 1024 {
		return Verifier{}, errors.New("password must contain 12 to 1024 bytes")
	}
	salt := make([]byte, 24)
	if _, err := rand.Read(salt); err != nil {
		return Verifier{}, err
	}
	salted := pbkdf2.Key([]byte(password), salt, iterations, 32, sha256.New)
	stored := sha256.Sum256(keyed(salted, "Client Key"))
	return Verifier{base64.StdEncoding.EncodeToString(salt), iterations, base64.StdEncoding.EncodeToString(stored[:]), base64.StdEncoding.EncodeToString(keyed(salted, "Server Key"))}, nil
}

type challenge struct {
	first, server, nonce string
	verifier             Verifier
}

func beginSCRAM(username, first string, verifier Verifier) (challenge, error) {
	escaped := strings.ReplaceAll(strings.ReplaceAll(username, "=", "=3D"), ",", "=2C")
	prefix := "n=" + escaped + ",r="
	if !strings.HasPrefix(first, prefix) {
		return challenge{}, errors.New("invalid SCRAM identity")
	}
	nonce := strings.TrimPrefix(first, prefix)
	if len(nonce) < 24 || len(nonce) > 256 || strings.ContainsAny(nonce, ",\r\n") {
		return challenge{}, errors.New("invalid SCRAM nonce")
	}
	nonce += randomToken()
	server := fmt.Sprintf("r=%s,s=%s,i=%d", nonce, verifier.Salt, verifier.Iterations)
	return challenge{first, server, nonce, verifier}, nil
}

func (exchange challenge) finish(final string) (string, error) {
	parts := strings.Split(final, ",p=")
	if len(parts) != 2 || parts[0] != "c=biws,r="+exchange.nonce {
		return "", errors.New("authentication failed")
	}
	proof, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil || len(proof) != 32 {
		return "", errors.New("authentication failed")
	}
	stored, err := base64.StdEncoding.DecodeString(exchange.verifier.StoredKey)
	if err != nil || len(stored) != 32 {
		return "", errors.New("invalid verifier")
	}
	serverKey, err := base64.StdEncoding.DecodeString(exchange.verifier.ServerKey)
	if err != nil || len(serverKey) != 32 {
		return "", errors.New("invalid verifier")
	}
	message := exchange.first + "," + exchange.server + "," + parts[0]
	signature := keyed(stored, message)
	for index := range proof {
		proof[index] ^= signature[index]
	}
	actual := sha256.Sum256(proof)
	if subtle.ConstantTimeCompare(actual[:], stored) != 1 {
		return "", errors.New("authentication failed")
	}
	return "v=" + base64.StdEncoding.EncodeToString(keyed(serverKey, message)), nil
}

func clientProof(password, first, server string) (string, string, error) {
	fields := strings.Split(server, ",")
	if len(fields) != 3 || !strings.HasPrefix(fields[0], "r=") || !strings.HasPrefix(fields[1], "s=") {
		return "", "", errors.New("invalid SCRAM challenge")
	}
	clientNonce := strings.Split(first, ",r=")
	if len(clientNonce) != 2 || !strings.HasPrefix(fields[0], "r="+clientNonce[1]) || len(fields[0]) <= len(clientNonce[1])+2 {
		return "", "", errors.New("invalid server nonce")
	}
	salt, err := base64.StdEncoding.DecodeString(fields[1][2:])
	if err != nil || len(salt) < 16 {
		return "", "", errors.New("invalid salt")
	}
	var rounds int
	if _, err = fmt.Sscanf(fields[2], "i=%d", &rounds); err != nil || rounds < 10000 || rounds > 1000000 {
		return "", "", errors.New("invalid SCRAM work factor")
	}
	salted := pbkdf2.Key([]byte(password), salt, rounds, 32, sha256.New)
	key := keyed(salted, "Client Key")
	stored := sha256.Sum256(key)
	final := "c=biws," + fields[0]
	message := first + "," + server + "," + final
	signature := keyed(stored[:], message)
	for index := range key {
		key[index] ^= signature[index]
	}
	return final + ",p=" + base64.StdEncoding.EncodeToString(key), "v=" + base64.StdEncoding.EncodeToString(keyed(keyed(salted, "Server Key"), message)), nil
}

type HBARule struct {
	CIDR      string `json:"cidr"`
	User      string `json:"user"`
	Workspace string `json:"workspace"`
	Method    string `json:"method"`
}

func allowedHBA(rules []HBARule, address, user, workspace string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	for _, rule := range rules {
		_, network, err := net.ParseCIDR(rule.CIDR)
		if err == nil && network.Contains(ip) && (rule.User == "*" || rule.User == user) && (rule.Workspace == "*" || rule.Workspace == workspace) {
			return rule.Method == "scram-sha-256"
		}
	}
	return false
}

type ConnectionURI struct{ Endpoint, Username, Password, Workspace string }

const DefaultPort = "7443"

func ParseURI(raw string, insecure bool) (ConnectionURI, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "fennec" || parsed.Host == "" || parsed.User == nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ConnectionURI{}, errors.New("invalid fennec connection URI")
	}
	if strings.Count(parsed.Host, ":") > 1 && !strings.HasPrefix(parsed.Host, "[") {
		return ConnectionURI{}, errors.New("IPv6 hosts require brackets")
	}
	workspace := strings.TrimPrefix(parsed.Path, "/")
	if (workspace != "" && !validName(workspace)) || !validName(parsed.User.Username()) {
		return ConnectionURI{}, errors.New("invalid user or workspace name")
	}
	scheme := "wss"
	if insecure {
		if parsed.Hostname() != "localhost" && !net.ParseIP(parsed.Hostname()).IsLoopback() {
			return ConnectionURI{}, errors.New("insecure connections require a loopback host")
		}
		scheme = "ws"
	}
	password, _ := parsed.User.Password()
	port := parsed.Port()
	if port == "" {
		if strings.HasSuffix(parsed.Host, ":") {
			return ConnectionURI{}, errors.New("empty explicit port")
		}
		port = DefaultPort
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 || parsed.Hostname() == "" {
		return ConnectionURI{}, errors.New("invalid connection port or host")
	}
	endpoint := url.URL{Scheme: scheme, Host: net.JoinHostPort(parsed.Hostname(), port), Path: "/v1"}
	return ConnectionURI{endpoint.String(), parsed.User.Username(), password, workspace}, nil
}
