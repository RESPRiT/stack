package mux

import (
	"os"
	"strconv"
	"strings"
)

// procStart identifies a process instance by its start time (field 22 of
// /proc/<pid>/stat, in clock ticks since boot), which a reused pid won't
// share and an exec keeps. Empty if unknown.
func procStart(pid int) string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	// comm (field 2) is parenthesized and may contain spaces; fields
	// after the last ')' start at field 3.
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return ""
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return ""
	}
	return f[19]
}
