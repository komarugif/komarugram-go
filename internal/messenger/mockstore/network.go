// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"time"

	"komarugram/internal/traffic"
)

// DemoTraffic is private to the demo. Trying reset cannot reach a real account.
func (s *Store) DemoTraffic(id string) *traffic.Meter {
	m := traffic.New()
	now := time.Now()
	for _, key := range []string{id, "demo-second", traffic.Shared} {
		m.Register(key, "", now.Add(-7*24*time.Hour))
	}
	const mb = 1 << 20
	m.Add(id, traffic.Counts{
		traffic.Telegram: {Sent: 16 * mb, Received: 57 * mb},
		traffic.Files:    {Sent: 240 * mb, Received: 1380 * mb},
		traffic.CDN:      {Sent: 530 << 10, Received: 356 * mb},
		traffic.Service:  {Sent: 2 * mb, Received: 3 * mb},
		traffic.Web:      {Received: 18 * mb},
	})
	m.Add("demo-second", traffic.Counts{traffic.Files: {Sent: 36 * mb, Received: 625 * mb}})
	m.Add(traffic.Shared, traffic.Counts{traffic.Resources: {Received: 85 * mb}})
	return m
}
