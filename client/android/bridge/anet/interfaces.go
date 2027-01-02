//go:build !android

package anet

import "net"

func Interfaces() ([]net.Interface, error)                           { return net.Interfaces() }
func InterfaceAddrsByInterface(i *net.Interface) ([]net.Addr, error) { return i.Addrs() }
