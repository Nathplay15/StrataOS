//go:build !windows

package removable

// Drives is Windows only.
func Drives() []string { return nil }

func driveLabel(root string) string { return root }
