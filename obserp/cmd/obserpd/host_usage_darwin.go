//go:build darwin && !ios && !mobileembed && cgo

package main

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include <mach/mach.h>
#include <mach/mach_host.h>
#include <sys/sysctl.h>
#include <IOKit/IOKitLib.h>
#include <CoreFoundation/CoreFoundation.h>

static uint64_t host_ticks(void) {
    host_cpu_load_info_data_t load;
    mach_msg_type_number_t count = HOST_CPU_LOAD_INFO_COUNT;
    mach_port_t host = mach_host_self();
    kern_return_t result = host_statistics(host, HOST_CPU_LOAD_INFO, (host_info_t)&load, &count);
    mach_port_deallocate(mach_task_self(), host);
    if (result != KERN_SUCCESS) return 0;
    uint32_t busy = load.cpu_ticks[CPU_STATE_USER] + load.cpu_ticks[CPU_STATE_SYSTEM] + load.cpu_ticks[CPU_STATE_NICE];
    return ((uint64_t)busy << 32) | load.cpu_ticks[CPU_STATE_IDLE];
}

static int host_memory(void) {
    uint64_t total;
    size_t len = sizeof(total);
    if (sysctlbyname("hw.memsize", &total, &len, NULL, 0) || !total) return -1;
    vm_statistics64_data_t vm = {0};
    mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
    mach_port_t host = mach_host_self();
    kern_return_t result = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vm, &count);
    mach_port_deallocate(mach_task_self(), host);
    if (result != KERN_SUCCESS || count < HOST_VM_INFO64_REV1_COUNT) return -1;
    // App memory, wired and compressed pages, excluding reclaimable file cache.
    int64_t pages = (int64_t)vm.internal_page_count - vm.purgeable_count + vm.wire_count + vm.compressor_page_count;
    if (pages < 0) return -1;
    return (int)((100.0 * pages * vm_kernel_page_size / total) + 0.5);
}

static int host_gpu(void) {
    // Apple Silicon exposes utilization through the accelerator's registry entry.
    io_service_t svc = IOServiceGetMatchingService(0, IOServiceMatching("IOAccelerator"));
    if (!svc) return -1;
    CFTypeRef stats = IORegistryEntryCreateCFProperty(svc, CFSTR("PerformanceStatistics"), kCFAllocatorDefault, 0);
    IOObjectRelease(svc);
    int n = -1;
    if (stats && CFGetTypeID(stats) == CFDictionaryGetTypeID()) {
        CFNumberRef value = CFDictionaryGetValue((CFDictionaryRef)stats, CFSTR("Device Utilization %"));
        if (value && CFGetTypeID(value) == CFNumberGetTypeID())
            CFNumberGetValue(value, kCFNumberIntType, &n);
    }
    if (stats) CFRelease(stats);
    return n;
}
*/
import "C"

import (
	"sync"
	"time"
)

var macSample struct {
	sync.Mutex
	at    time.Time
	last  [2]uint32
	valid bool
	usage map[string]int
}

func hostUsage() map[string]int {
	macSample.Lock()
	defer macSample.Unlock()
	now := time.Now()
	elapsed := now.Sub(macSample.at)
	if elapsed < time.Second {
		return macSample.usage
	}
	out := map[string]int{}
	if raw := uint64(C.host_ticks()); raw != 0 {
		ticks := [2]uint32{uint32(raw), uint32(raw >> 32)}
		if macSample.valid && elapsed < 10*time.Second {
			idle, busy := uint64(ticks[0]-macSample.last[0]), uint64(ticks[1]-macSample.last[1])
			if total := idle + busy; total != 0 {
				out["cpu"] = int((busy*100 + total/2) / total)
			}
		}
		macSample.last, macSample.valid = ticks, true
	} else {
		macSample.valid = false
	}
	if v := int(C.host_memory()); v >= 0 && v <= 100 {
		out["ram"] = v
	}
	if v := int(C.host_gpu()); v >= 0 && v <= 100 {
		out["gpu"] = v
	}
	macSample.at, macSample.usage = now, out
	return out
}
