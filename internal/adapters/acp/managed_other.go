//go:build !linux

package acp

import (
	"context"
	"errors"
	"os/exec"
)

func StartManaged(context.Context, string, *exec.Cmd) (*Runtime, error) {
	return nil, errors.New("managed ACP runtimes currently require Linux")
}
