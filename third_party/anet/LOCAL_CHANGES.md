# Local anet changes

Base: [wlynxg/anet](https://github.com/wlynxg/anet) v0.0.5, the version Pion
requires (`pkg/tgcall`); the root go.mod selects this copy with a `replace`.
It lists the network interfaces on Android, where Go's `net.Interfaces` is
refused by the system from Android 11 on.

Upstream asks the kernel over netlink and writes the names it learns into
`net.zoneCache`, a variable of Go's own reached with `go:linkname`. Go's linker
refuses that since 1.23 unless it is told not to check
(`-ldflags=-checklinkname=0`), so the APK did not link:

    link: github.com/wlynxg/anet: invalid reference to net.zoneCache

Here `interface_android.go` asks the C library's `getifaddrs` instead, which
every Android from 7 on has, and nothing of Go's is touched. Left out are
`InterfaceByIndex` and `InterfaceByName`, which only Android had and nobody
here calls, and the `mobile` directory.
