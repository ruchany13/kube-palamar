//go:build !windows

package mcp

import "syscall"

const connRefused = syscall.ECONNREFUSED
