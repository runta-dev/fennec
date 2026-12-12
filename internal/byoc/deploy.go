package byoc

import (
	_ "embed"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// DefaultImage is the published self-hosted cloud image.
const DefaultImage = "ghcr.io/runta-dev/fennec-cloud"

//go:embed browser-seccomp.json
var browserSeccomp string

// Deployment describes one self-hosted computer to start with Docker on a
// server the user already reaches over SSH.
type Deployment struct {
	Image     string
	Container string
	Volume    string
	Port      int
	DeviceKey string
	// Bind is the server address the SSH port is published on. Empty keeps
	// Docker's default: every interface of the server.
	Bind string
	// Memory and CPUs are optional limits handed to docker run unchanged.
	Memory string
	CPUs   string
}

var (
	imagePattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*(?::[0-9]+)?(?:/[a-z0-9._-]+)*(?::[A-Za-z0-9._-]{1,128})?(?:@sha256:[a-f0-9]{64})?$`)
	containerPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
	memoryPattern    = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?[a-zA-Z]{0,2}$`)
	cpusPattern      = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)
)

// Validate rejects any value that could change the meaning of the script.
func (d Deployment) Validate() error {
	if !imagePattern.MatchString(d.Image) || strings.Contains(d.Image, "..") {
		return errors.New("invalid image reference")
	}
	if !containerPattern.MatchString(d.Container) || !containerPattern.MatchString(d.Volume) {
		return errors.New("invalid container or volume name")
	}
	if d.Port < 1 || d.Port > 65535 {
		return errors.New("invalid port")
	}
	if d.Bind != "" && net.ParseIP(d.Bind) == nil {
		return errors.New("invalid bind address: use an IP address of the server")
	}
	if d.Memory != "" && !memoryPattern.MatchString(d.Memory) {
		return errors.New("invalid memory limit")
	}
	if d.CPUs != "" && !cpusPattern.MatchString(d.CPUs) {
		return errors.New("invalid CPU limit")
	}
	if _, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(d.DeviceKey)); err != nil || len(options) != 0 || strings.TrimSpace(string(rest)) != "" || strings.ContainsAny(d.DeviceKey, "'\n\r") {
		return errors.New("invalid device key")
	}
	return nil
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }

// hostKeyMarker prefixes the line that carries the computer's host public key.
const hostKeyMarker = "FENNEC_HOST_KEY="

// listenMarker prefixes each server address the SSH port is published on.
const listenMarker = "FENNEC_LISTEN="

// publish is docker run's -p value. Docker wants an IPv6 address in brackets.
func (d Deployment) publish() string {
	port := strconv.Itoa(d.Port)
	switch {
	case d.Bind == "":
		return port + ":22"
	case strings.Contains(d.Bind, ":"):
		return "[" + d.Bind + "]:" + port + ":22"
	}
	return d.Bind + ":" + port + ":22"
}

// limits are the docker run resource options, empty when none was asked for.
func (d Deployment) limits() string {
	var options []string
	if d.Memory != "" {
		options = append(options, "--memory", shellQuote(d.Memory))
	}
	if d.CPUs != "" {
		options = append(options, "--cpus", shellQuote(d.CPUs))
	}
	return strings.Join(options, " ")
}

// Script is a POSIX shell script that starts the computer, or reuses an
// existing container on the same volume and authorizes the device on it, then
// prints the computer's host public key and the addresses its SSH port is
// published on. An existing container keeps the address and limits it was
// created with. It runs as the SSH user on the
// server and uses sudo for Docker only when it must and can without a prompt.
func (d Deployment) Script() (string, error) {
	if err := d.Validate(); err != nil {
		return "", err
	}
	changed := "no"
	if d.Bind != "" || d.Memory != "" || d.CPUs != "" {
		changed = "yes"
	}
	return fmt.Sprintf(`set -eu
image=%s
name=%s
volume=%s
publish=%s
key=%s
docker=docker
if ! docker info >/dev/null 2>&1; then
  if command -v docker >/dev/null 2>&1 && sudo -n docker info >/dev/null 2>&1; then
    docker="sudo -n docker"
  else
    echo "Docker is not available to this user on the server" >&2
    exit 69
  fi
fi
if $docker container inspect "$name" >/dev/null 2>&1; then
  $docker start "$name" >/dev/null
  if [ %s = yes ]; then
    echo "The container $name already exists and keeps its address and limits. To change them, remove it (docker rm -f $name; the volume keeps its data) and deploy again." >&2
  fi
else
  # Pull the current release of the tag; an image already on the server (a local
  # build, or a registry that is unreachable right now) is used as is.
  if ! $docker pull "$image" >&2; then
    $docker image inspect "$image" >/dev/null 2>&1 || exit 69
    echo "Using the image already on this server" >&2
  fi
  profile=$(mktemp)
  trap 'rm -f "$profile"' EXIT HUP INT TERM
  printf '%%s' %s > "$profile"
  $docker run -d --name "$name" --restart unless-stopped --security-opt "seccomp=$profile" -p "$publish" %s -v "$volume:/home/fennec" -e "FENNEC_AUTHORIZED_KEY=$key" "$image" >/dev/null
fi
tries=0
until $docker exec "$name" fennec-cloud fingerprint >/dev/null 2>&1; do
  tries=$((tries + 1))
  if [ "$tries" -ge 60 ]; then
    $docker logs --tail 20 "$name" >&2 || true
    echo "The Fennec cloud computer did not start" >&2
    exit 70
  fi
  sleep 1
done
$docker exec "$name" fennec-cloud authorize "$key" >&2
printf '%%s%%s\n' %s "$($docker exec "$name" cat /home/fennec/.fennec-host/ssh_host_ed25519_key.pub)"
$docker port "$name" 22/tcp 2>/dev/null | sed 's/^/%s/' || true
`, shellQuote(d.Image), shellQuote(d.Container), shellQuote(d.Volume), shellQuote(d.publish()), shellQuote(d.DeviceKey), changed, shellQuote(browserSeccomp), d.limits(), shellQuote(hostKeyMarker), listenMarker), nil
}

// ParseListenOutput returns the addresses the script reported the computer's
// SSH port is published on, such as 0.0.0.0:2222. Anything that is not an IP
// address and a port is dropped: the list is only shown to the user.
func ParseListenOutput(output string) []string {
	var found []string
	for _, line := range strings.Split(output, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), listenMarker)
		if !ok {
			continue
		}
		if address, ok := ListenAddress(value); ok && len(found) < 8 {
			found = append(found, address)
		}
	}
	return found
}

// ListenAddress normalizes one published address, an IP address and a port.
func ListenAddress(value string) (string, bool) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(value))
	if err != nil || net.ParseIP(host) == nil {
		return "", false
	}
	if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

// ParseDeployOutput returns the host public key the script printed.
func ParseDeployOutput(output string) (string, error) {
	var found string
	for _, line := range strings.Split(output, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), hostKeyMarker)
		if !ok {
			continue
		}
		if found != "" {
			return "", errors.New("the server reported more than one host key")
		}
		key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(value))
		if err != nil || len(options) != 0 || strings.TrimSpace(string(rest)) != "" {
			return "", errors.New("the server reported an invalid host key")
		}
		found = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	}
	if found == "" {
		return "", errors.New("the server did not report the computer's host key")
	}
	return found, nil
}
