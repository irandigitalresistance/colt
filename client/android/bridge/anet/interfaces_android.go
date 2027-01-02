// Package anet adapts Android's public getifaddrs API for Pion stdnet.
// The upstream module links private Go net symbols that no longer exist.
package anet

/*
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <string.h>

static int read_address(const struct sockaddr *addr, char *out) {
 if (addr == NULL) return 0;
 if (addr->sa_family == AF_INET) {
  memcpy(out, &((const struct sockaddr_in*)addr)->sin_addr, 4);
  return 4;
 }
 if (addr->sa_family == AF_INET6) {
  memcpy(out, &((const struct sockaddr_in6*)addr)->sin6_addr, 16);
  return 16;
 }
 return 0;
}
*/
import "C"

import (
	"net"
	"unsafe"
)

func snapshot() ([]net.Interface, map[string][]net.Addr, error) {
	var first *C.struct_ifaddrs
	if rc, err := C.getifaddrs(&first); rc != 0 {
		return nil, nil, err
	}
	defer C.freeifaddrs(first)
	var devices []net.Interface
	addrs := make(map[string][]net.Addr)
	for p := first; p != nil; p = p.ifa_next {
		if p.ifa_name == nil || p.ifa_addr == nil {
			continue
		}
		name := C.GoString(p.ifa_name)
		var ip, mask [16]byte
		size := int(C.read_address(p.ifa_addr, (*C.char)(unsafe.Pointer(&ip[0]))))
		if size == 0 || int(C.read_address(p.ifa_netmask, (*C.char)(unsafe.Pointer(&mask[0])))) != size {
			continue
		}
		if _, ok := addrs[name]; !ok {
			idx := int(C.if_nametoindex(p.ifa_name))
			if idx == 0 {
				continue
			}
			var flags net.Flags
			if p.ifa_flags&C.IFF_UP != 0 {
				flags |= net.FlagUp
			}
			if p.ifa_flags&C.IFF_LOOPBACK != 0 {
				flags |= net.FlagLoopback
			}
			if p.ifa_flags&C.IFF_MULTICAST != 0 {
				flags |= net.FlagMulticast
			}
			if p.ifa_flags&C.IFF_POINTOPOINT != 0 {
				flags |= net.FlagPointToPoint
			}
			devices = append(devices, net.Interface{Name: name, Index: idx, Flags: flags})
		}
		addrs[name] = append(addrs[name], &net.IPNet{IP: ip[:size], Mask: mask[:size]})
	}
	return devices, addrs, nil
}
func Interfaces() ([]net.Interface, error) { ifs, _, err := snapshot(); return ifs, err }
func InterfaceAddrsByInterface(i *net.Interface) ([]net.Addr, error) {
	_, addrs, err := snapshot()
	return addrs[i.Name], err
}
