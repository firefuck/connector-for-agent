package securefile

import "syscall"

// ONonblock is added to file opens so a FIFO swapped in after the stat check
// cannot block the caller.
const ONonblock = syscall.O_NONBLOCK
