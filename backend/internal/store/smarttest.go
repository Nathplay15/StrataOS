package store

import "time"

// SmartResult is one SMART self-test of one disk (0.24): started by a disk
// test plan (a Schedule of type "smart") or by "Test now", and followed
// until the disk reports its result.
type SmartResult struct {
	ID string `json:"id"`
	// Disk identifies the disk across reboots: its serial number, else its
	// stable /dev/disk/by-id path, else its device path.
	Disk   string `json:"disk"`
	Device string `json:"device"` // /dev path when the test started
	Model  string `json:"model,omitempty"`
	Serial string `json:"serial,omitempty"`
	Kind   string `json:"kind"` // short | long
	// Plan: the schedule that started it ("" for "Test now").
	Plan     string    `json:"plan,omitempty"`
	PlanName string    `json:"planName,omitempty"`
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended,omitzero"`
	// Status: running | passed | failed | aborted | skipped | unsupported.
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// MaxSmartResultsPerDisk is how many results each disk keeps.
const MaxSmartResultsPerDisk = 20
