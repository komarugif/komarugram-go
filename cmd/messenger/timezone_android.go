// SPDX-License-Identifier: Unlicense OR MIT

package main

/*
#include <time.h>

static long zone_offset(void) {
	time_t now = time(NULL);
	struct tm local;
	if (localtime_r(&now, &local) == NULL) {
		return 0;
	}
	return local.tm_gmtoff;
}
*/
import "C"

import (
	"log"
	"time"
	// The zones, for a system whose own are not where Go looks for them.
	_ "time/tzdata"
)

// useTimeZone makes the zone of the device Go's local one, which is UTC on
// Android otherwise (time.initLocal there): the times of messages were in it.
// As on other systems, a zone changed later is taken at the next start.
func useTimeZone() {
	name := systemProperty("persist.sys.timezone")
	if name != "" {
		zone, err := time.LoadLocation(name)
		if err == nil {
			time.Local = zone
			return
		}
		log.Printf("the time zone: %v", err)
	}
	// Not a zone of the database, "GMT+03:00" say: as far from UTC as now.
	time.Local = time.FixedZone(name, int(C.zone_offset()))
}
