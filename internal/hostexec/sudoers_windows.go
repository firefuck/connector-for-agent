package hostexec

import "errors"

func ConfigureSudoers(op, user string) (string, error) {
	return "", errors.New("sudoers is Linux-only")
}
