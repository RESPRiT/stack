package mux

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// procStart identifies a process instance by its start time, which a
// reused pid won't share and an exec keeps. Empty if unknown.
func procStart(pid int) string {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp.Proc.P_pid != int32(pid) {
		return ""
	}
	t := kp.Proc.P_starttime
	return strconv.FormatInt(int64(t.Sec), 10) + "." + strconv.FormatInt(int64(t.Usec), 10)
}
