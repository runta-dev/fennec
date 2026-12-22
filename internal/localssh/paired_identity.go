package localssh

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/crypto/ssh"
)

func pairedIdentity(home, device string) (ssh.Signer, error) {
	if !deviceIDPattern.MatchString(device) {
		return nil, fmt.Errorf("invalid device")
	}
	file, err := os.OpenFile(filepath.Join(home, ".ssh", "fennec", device), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16384 {
		return nil, fmt.Errorf("invalid pairing identity")
	}
	data, err := io.ReadAll(io.LimitReader(file, 16385))
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(data)
}
