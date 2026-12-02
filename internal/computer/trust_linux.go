package computer

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

var trustMu sync.Mutex

func syncBrowserCA(home string, command func(string, ...string) *exec.Cmd) error {
	const certificatePath = "/usr/local/share/ca-certificates/runta-egress.crt"
	data, err := os.ReadFile(certificatePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return errors.New("invalid managed egress certificate")
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	if _, err := certificate.Verify(x509.VerifyOptions{}); err != nil {
		return fmt.Errorf("managed egress certificate is not trusted by the system: %w", err)
	}
	if !certificate.IsCA {
		return errors.New("managed egress certificate is not a CA")
	}
	trustMu.Lock()
	defer trustMu.Unlock()
	nickname := fmt.Sprintf("Runta Egress CA %x", sha256.Sum256(block.Bytes))
	for _, relative := range []string{".pki/nssdb", ".local/share/pki/nssdb"} {
		path := filepath.Join(home, relative)
		database := "sql:" + path
		if err := command("mkdir", "-p", "-m", "0700", path).Run(); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(path, "cert9.db")); errors.Is(err, os.ErrNotExist) {
			if err := command("certutil", "-N", "--empty-password", "-d", database).Run(); err != nil {
				return err
			}
		}
		if err := command("certutil", "-L", "-d", database, "-n", nickname).Run(); err != nil {
			if err := command("certutil", "-A", "-d", database, "-t", "C,,", "-n", nickname, "-i", certificatePath).Run(); err != nil {
				return err
			}
		}
		listing, err := command("certutil", "-L", "-d", database).Output()
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(listing), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 5 || strings.Join(fields[:3], " ") != "Runta Egress CA" || len(fields[3]) != 64 {
				continue
			}
			old := strings.Join(fields[:4], " ")
			if old != nickname {
				if err := command("certutil", "-D", "-d", database, "-n", old).Run(); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
