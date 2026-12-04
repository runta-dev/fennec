package tailnet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func revokeComputer(ctx context.Context, p paths, computer Computer) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw, err := cli(ctx, p, "status", "--json")
	if err != nil {
		return fmt.Errorf("cannot verify the worker identity")
	}
	var status backend
	if json.Unmarshal(raw, &status) != nil || status.BackendState != "Running" {
		return fmt.Errorf("Tailscale must be connected to revoke worker access")
	}
	var target *node
	for _, peer := range status.Peer {
		if peer != nil && peer.ID == computer.ID {
			target = peer
			break
		}
	}
	if target == nil || !target.Online || len(target.TailscaleIPs) == 0 {
		return fmt.Errorf("worker must be online to revoke its SSH key")
	}
	if len(target.SSH_HostKeys) > 0 && portOr22(computer.Port) == 22 {
		return fmt.Errorf("revoke this worker's Tailscale SSH access in the tailnet policy before removing it")
	}
	public, err := os.ReadFile(p.key() + ".pub")
	if err != nil {
		return fmt.Errorf("the original cloud public key is required for revocation")
	}
	key, _, _, rest, err := ssh.ParseAuthorizedKey(public)
	if err != nil || len(bytes.TrimSpace(rest)) != 0 {
		return fmt.Errorf("invalid cloud public key")
	}
	private, err := os.ReadFile(p.key())
	if err != nil {
		return fmt.Errorf("the original cloud private key is required for revocation")
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil || !bytes.Equal(signer.PublicKey().Marshal(), key.Marshal()) {
		return fmt.Errorf("cloud SSH key pair does not match")
	}
	hostKey, err := knownhosts.New(p.knownHosts())
	if err != nil {
		return fmt.Errorf("the worker's verified SSH host key is required for revocation")
	}
	host, port := target.TailscaleIPs[0], portOr22(computer.Port)
	connection, err := dial(ctx, p, host, port)
	if err != nil {
		return fmt.Errorf("cannot reach worker to revoke its SSH key")
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	config := &ssh.ClientConfig{
		User: computer.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: hostKey,
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	var known *knownhosts.KeyError
	if errors.As(hostKey(address, &net.TCPAddr{IP: net.ParseIP(host), Port: port}, signer.PublicKey()), &known) {
		for _, wanted := range known.Want {
			if wanted.Key.Type() == ssh.KeyAlgoRSA {
				config.HostKeyAlgorithms = append(config.HostKeyAlgorithms, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
			} else {
				config.HostKeyAlgorithms = append(config.HostKeyAlgorithms, wanted.Key.Type())
			}
		}
	}
	transport, channels, requests, err := ssh.NewClientConn(connection, address, config)
	if err != nil {
		return fmt.Errorf("could not authenticate the worker for key revocation")
	}
	client := ssh.NewClient(transport, channels, requests)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("could not open worker key revocation session")
	}
	defer session.Close()
	script := revokeKeyCommand(key)
	if target.OS == "windows" {
		script = "powershell -NoProfile -NonInteractive -EncodedCommand " + encodePowerShell(revokeWindowsKeyCommand(key))
	}
	if err := session.Run(script); err != nil {
		return fmt.Errorf("worker did not confirm SSH key revocation; retry when reachable")
	}
	fresh, err := dial(ctx, p, host, port)
	if err != nil {
		return fmt.Errorf("key removed, but a fresh SSH connection could not verify revocation")
	}
	defer fresh.Close()
	stopFresh := context.AfterFunc(ctx, func() { fresh.Close() })
	defer stopFresh()
	transport, channels, requests, err = ssh.NewClientConn(fresh, address, config)
	if err == nil {
		ssh.NewClient(transport, channels, requests).Close()
		return fmt.Errorf("worker still accepts the cloud identity; review other SSH authorization sources")
	}
	if strings.Contains(err.Error(), "unable to authenticate") {
		return nil
	}
	return fmt.Errorf("key removed, but fresh SSH authentication denial could not be confirmed")
}

func revokeWindowsKeyCommand(key ssh.PublicKey) string {
	fields := strings.Fields(string(ssh.MarshalAuthorizedKey(key)))
	return `$ErrorActionPreference='Stop'
$administrator=([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole('Administrators')
$file=if($administrator){"$env:ProgramData\ssh\administrators_authorized_keys"}else{"$HOME\.ssh\authorized_keys"}
if(!(Test-Path -LiteralPath $file)){exit 0}
$directory=Split-Path $file
foreach($path in @($directory,$file)){if((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Linked SSH paths require manual review'}}
$lock=[IO.File]::Open((Join-Path $directory '.fennec-revoke.lock'),[IO.FileMode]::OpenOrCreate,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None)
$temporary=Join-Path $directory ([IO.Path]::GetRandomFileName())
try {
  $original=[IO.File]::ReadAllBytes($file)
  $text=[Text.Encoding]::UTF8.GetString($original).TrimStart([char]0xFEFF)
  $lines=New-Object 'System.Collections.Generic.List[string]'
  foreach($line in $text.Split([char]10)){
    $parts=[regex]::Matches($line,'(?:[^\s"\\]|\\.|"(?:[^"\\]|\\.)*")+')
    $remove=$false
    if($parts.Count -ge 2 -and !$parts[0].Value.StartsWith('#')){
      $remove=($parts[0].Value -ceq '` + fields[0] + `' -and $parts[1].Value -ceq '` + fields[1] + `')
      if($parts.Count -ge 3){$remove=$remove -or ($parts[1].Value -ceq '` + fields[0] + `' -and $parts[2].Value -ceq '` + fields[1] + `')}
    }
    if(!$remove){$lines.Add($line)}
  }
  [IO.File]::WriteAllText($temporary,($lines -join "` + "`n" + `"),(New-Object Text.UTF8Encoding($false)))
  Set-Acl -LiteralPath $temporary -AclObject (Get-Acl -LiteralPath $file)
  if([Convert]::ToBase64String([IO.File]::ReadAllBytes($file)) -cne [Convert]::ToBase64String($original)){throw 'SSH authorization changed concurrently'}
  [IO.File]::Replace($temporary,$file,$null)
} finally {
  if(Test-Path -LiteralPath $temporary){Remove-Item -LiteralPath $temporary -Force}
  $lock.Dispose()
}`
}

func revokeKeyCommand(key ssh.PublicKey) string {
	fields := strings.Fields(string(ssh.MarshalAuthorizedKey(key)))
	return `sh -c 'set -eu
umask 077
directory="$HOME/.ssh"
file="$directory/authorized_keys"
[ ! -L "$directory" ] && [ ! -L "$file" ]
[ -e "$file" ] || exit 0
[ -f "$file" ]
lock="$directory/.fennec-revoke.lock"
mkdir "$lock"
trap '\''rm -f "$lock/original" "$lock/next"; rmdir "$lock"'\'' EXIT HUP INT TERM
cp "$file" "$lock/original"
awk -v kind=` + fields[0] + ` -v body=` + fields[1] + ` '\''
function token(line, offset,    result, quoted, escaped, cursor, character) {
  result = ""; quoted = 0; escaped = 0
  for (cursor = offset; cursor <= length(line); cursor++) {
    character = substr(line, cursor, 1)
    if (!quoted && !escaped && character ~ /[ \t]/) {
      if (result != "") break
      continue
    }
    result = result character
    if (escaped) escaped = 0
    else if (character == "\\") escaped = 1
    else if (character == "\"") quoted = !quoted
  }
  nextOffset = cursor + 1
  return result
}
{
  first = token($0, 1)
  if (first ~ /^#/ || first == "") { print; next }
  second = token($0, nextOffset)
  if (first == kind && second == body) next
  third = token($0, nextOffset)
  if (second == kind && third == body) next
  print
}'\'' "$lock/original" > "$lock/next"
chmod 600 "$lock/next"
cmp -s "$file" "$lock/original"
mv "$lock/next" "$file"
'`
}
