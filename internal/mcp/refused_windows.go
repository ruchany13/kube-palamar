package mcp

import "golang.org/x/sys/windows"

// syscall.ECONNREFUSED is not what Windows sockets return.
const connRefused = windows.WSAECONNREFUSED
