// Changed for KomaruGram: the interfaces come from getifaddrs
// (LOCAL_CHANGES.md).

//go:build android && cgo

package anet

/*
#include <ifaddrs.h>
#include <net/if.h>
#include <netinet/in.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/socket.h>
#include <unistd.h>

typedef struct {
	char name[IF_NAMESIZE];
	unsigned int index, flags;
	int mtu, family, prefix; // family is 0 for an entry without an address
	unsigned char addr[16];
} entry;

static int prefix_of(const unsigned char *mask, int n) {
	int bits = 0;
	for (int i = 0; i < n; i++) {
		bits += __builtin_popcount(mask[i]);
	}
	return bits;
}

// Lists an entry for each address of each interface, room of them at most, or
// -1.
static int list(entry *out, int room) {
	struct ifaddrs *all;
	if (getifaddrs(&all) != 0) {
		return -1;
	}
	int n = 0, fd = socket(AF_INET, SOCK_DGRAM | SOCK_CLOEXEC, 0);
	for (struct ifaddrs *a = all; a != NULL && n < room; a = a->ifa_next) {
		entry *e = &out[n];
		memset(e, 0, sizeof *e);
		if (a->ifa_name == NULL || strlen(a->ifa_name) >= sizeof e->name || (e->index = if_nametoindex(a->ifa_name)) == 0) {
			continue;
		}
		strcpy(e->name, a->ifa_name);
		e->flags = a->ifa_flags;
		struct ifreq request;
		memset(&request, 0, sizeof request);
		strcpy(request.ifr_name, a->ifa_name);
		e->mtu = fd >= 0 && ioctl(fd, SIOCGIFMTU, &request) == 0 ? request.ifr_mtu : 1500;
		if (a->ifa_addr != NULL && a->ifa_addr->sa_family == AF_INET) {
			e->family = 4;
			memcpy(e->addr, &((struct sockaddr_in *)a->ifa_addr)->sin_addr, 4);
			e->prefix = a->ifa_netmask ? prefix_of((unsigned char *)&((struct sockaddr_in *)a->ifa_netmask)->sin_addr, 4) : 32;
		} else if (a->ifa_addr != NULL && a->ifa_addr->sa_family == AF_INET6) {
			e->family = 6;
			memcpy(e->addr, &((struct sockaddr_in6 *)a->ifa_addr)->sin6_addr, 16);
			e->prefix = a->ifa_netmask ? prefix_of((unsigned char *)&((struct sockaddr_in6 *)a->ifa_netmask)->sin6_addr, 16) : 128;
		}
		n++;
	}
	if (fd >= 0) {
		close(fd);
	}
	freeifaddrs(all);
	return n;
}
*/
import "C"

import (
	"errors"
	"net"
	"unsafe"
)

func entries() ([]C.entry, error) {
	out := make([]C.entry, 256)
	n := C.list(&out[0], C.int(len(out)))
	if n < 0 {
		return nil, &net.OpError{Op: "route", Net: "ip+net", Err: errors.New("getifaddrs failed")}
	}
	return out[:n], nil
}

// Interfaces returns a list of the system's network interfaces.
func Interfaces() ([]net.Interface, error) {
	all, err := entries()
	if err != nil {
		return nil, err
	}
	var out []net.Interface
	seen := map[int]bool{}
	for i := range all {
		e := &all[i]
		if seen[int(e.index)] {
			continue
		}
		seen[int(e.index)] = true
		var flags net.Flags
		for _, f := range []struct {
			has C.uint
			is  net.Flags
		}{
			{C.IFF_UP, net.FlagUp}, {C.IFF_RUNNING, net.FlagRunning}, {C.IFF_BROADCAST, net.FlagBroadcast},
			{C.IFF_LOOPBACK, net.FlagLoopback}, {C.IFF_POINTOPOINT, net.FlagPointToPoint}, {C.IFF_MULTICAST, net.FlagMulticast},
		} {
			if e.flags&f.has != 0 {
				flags |= f.is
			}
		}
		out = append(out, net.Interface{Index: int(e.index), MTU: int(e.mtu), Name: C.GoString(&e.name[0]), Flags: flags})
	}
	return out, nil
}

// InterfaceAddrs returns a list of the system's unicast interface addresses.
func InterfaceAddrs() ([]net.Addr, error) { return addrs(0) }

// InterfaceAddrsByInterface returns a list of the system's unicast interface
// addresses by specific interface.
func InterfaceAddrsByInterface(ifi *net.Interface) ([]net.Addr, error) {
	if ifi == nil {
		return nil, &net.OpError{Op: "route", Net: "ip+net", Err: errors.New("invalid network interface")}
	}
	return addrs(ifi.Index)
}

// addrs are those of the interface index, or of all for 0.
func addrs(index int) ([]net.Addr, error) {
	all, err := entries()
	if err != nil {
		return nil, err
	}
	var out []net.Addr
	for i := range all {
		e := &all[i]
		if e.family == 0 || index != 0 && int(e.index) != index {
			continue
		}
		size := net.IPv4len
		if e.family == 6 {
			size = net.IPv6len
		}
		ip := net.IP(C.GoBytes(unsafe.Pointer(&e.addr[0]), C.int(size)))
		out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(int(e.prefix), 8*size)})
	}
	return out, nil
}

// SetAndroidVersion does nothing: every Android from 7 on has getifaddrs.
func SetAndroidVersion(version uint) {}
