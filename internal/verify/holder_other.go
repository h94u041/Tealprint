//go:build !windows

package verify

import "errors"

// HolderOf cannot tell here yet: only Windows is done.
func HolderOf(int) (Holder, bool) { return Holder{}, false }

// StopHolder is only done on Windows.
func StopHolder(int) error { return errors.New("這個平台還不能換掉占用埠的程式") }
