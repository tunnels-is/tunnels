//go:build darwin || freebsd || openbsd

package client

// utun reads at offset-4 for the 4-byte address-family header.
const tunReadOffset = 16
