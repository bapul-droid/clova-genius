package usb

const (
	BulkSmallSliceMaxBytes = 4096
	BulkSmallTimeoutMs     = 4000
	BulkDefaultTimeoutMs   = 15000
)

// BulkTransferTimeoutMs returns a proportional WinUSB bulk-OUT timeout:
// 4 KiB slices time out in 4,000 ms (fast failover if U-Boot bulk OUT stalls),
// while larger transfers retain the 15,000 ms ceiling.
func BulkTransferTimeoutMs(dataLen int) uint32 {
	if dataLen <= BulkSmallSliceMaxBytes {
		return BulkSmallTimeoutMs
	}
	return BulkDefaultTimeoutMs
}
