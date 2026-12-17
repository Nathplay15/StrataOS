package api

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// The guided storage (setup wizard, "Create storage"): the whole plan —
// RAID array then volume — is one job of the server, so a closed tab or a
// lost connection never leaves an array without its volume. The wizard
// keeps the job in its state (SetupState.StorageJob) and follows it again
// after a reload; when the job finished while nobody watched, the volume
// is recorded in the wizard's state by the job itself.

// storagePlanReq is a plan of StorageAssistant.tsx (plan()).
type storagePlanReq struct {
	Kind    string   `json:"kind"` // btrfs-single | btrfs-raid1 | raid5
	Name    string   `json:"name"`
	Devices []string `json:"devices"`
	// Setup: the plan of the first-run wizard (its state follows the job).
	Setup bool `json:"setup"`
}

// planSteps validates a plan and returns the RAID array to create first
// (nil: none) and the volume request.
func planSteps(req storagePlanReq) (*storage.CreateRaidReq, storage.CreateFSReq, error) {
	if err := storage.ValidName(req.Name); err != nil {
		return nil, storage.CreateFSReq{}, err
	}
	if len(req.Devices) == 0 {
		return nil, storage.CreateFSReq{}, fmt.Errorf("choose at least one disk")
	}
	vol := storage.CreateFSReq{Name: req.Name, FSType: "btrfs", Devices: req.Devices, DataProfile: "single", Compression: true}
	switch req.Kind {
	case "btrfs-single":
	case "btrfs-raid1":
		if len(req.Devices) != 2 {
			return nil, vol, fmt.Errorf("a mirror needs two disks")
		}
		vol.DataProfile = "raid1"
	case "raid5":
		if len(req.Devices) < 3 {
			return nil, vol, fmt.Errorf("RAID 5 needs at least 3 disks")
		}
		vol.Devices = []string{"/dev/md/" + req.Name}
		return &storage.CreateRaidReq{Name: req.Name, Level: "5", Devices: req.Devices}, vol, nil
	default:
		return nil, vol, fmt.Errorf("unknown storage plan")
	}
	return nil, vol, nil
}

// usbDevices returns the devices of paths that are USB disks (kept for
// backups: the guided storage never uses them).
func usbDevices(disks []storage.BlockDevice, paths []string) []string {
	var out []string
	for _, p := range paths {
		for _, d := range disks {
			if d.Transport == "usb" && (d.Path == p || "/dev/"+d.Name == p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// recordVolume adds a volume created by a job to the configuration.
func (s *Server) recordVolume(req storage.CreateFSReq, uuid, mp, managed string) error {
	profile := ""
	if req.FSType == "btrfs" {
		profile = req.DataProfile
		// The list of Btrfs filesystems is kept 10 s: a fresh one
		// includes the new volume, to record its disks right away.
		defer forgetBtrfsList()
	}
	onUSB := usbOf(blockOrNil()).isUSB(store.Volume{Devices: req.Devices})
	return s.store.Update(func(st *store.State) error {
		v := &store.Volume{ID: shortID(), Name: req.Name, Devices: req.Devices, FSType: req.FSType, UUID: uuid, MountPoint: mp, Profile: profile, ManagedVG: managed, CreatedAt: time.Now(), USB: onUSB}
		st.Volumes = append(st.Volumes, v)
		return nil
	})
}

func (s *Server) storagePlanRoutes() {
	s.admin("POST /api/storage/plan", func(r *http.Request) (any, error) {
		var req storagePlanReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		raid, vol, err := planSteps(req)
		if err != nil {
			return nil, badErr(err)
		}
		if s.volumeNameTaken(req.Name) {
			return nil, badRequest("a volume with this name already exists")
		}
		if disks, err := storage.ListDisks(); err == nil {
			if usb := usbDevices(disks, req.Devices); len(usb) > 0 {
				return nil, badRequest(fmt.Sprintf("%s is a USB disk: it is kept for backups and not used for storage", strings.Join(usb, ", ")))
			}
		}
		if err := storage.ValidateFreeWholeDisks(req.Devices); err != nil {
			return nil, badErr(err)
		}
		if raid == nil {
			if err := storage.ValidateFilesystemRequest(vol); err != nil {
				return nil, badErr(err)
			}
		}
		s.audit(r, "storage", fmt.Sprintf("Creating storage %s (%s) on %s", req.Name, req.Kind, strings.Join(req.Devices, ", ")))
		snap := s.jobs.Start("volume", "Create storage "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			// Erasing disks halfway would leave nothing usable: the plan runs to its end.
			j.SetCancellable(false, "the disks are being prepared")
			if raid != nil {
				j.Logf("Creating RAID 5 array…")
				dev, err := storage.CreateRaid(ctx, *raid, j.Logf)
				if err != nil {
					return err
				}
				j.Logf("Array %s created. Initial sync runs in the background; the array is usable now.", dev)
			}
			j.Logf("Creating volume…")
			uuid, mp, err := storage.CreateFilesystem(ctx, vol, j.Logf)
			if err != nil {
				return err
			}
			if err := s.recordVolume(vol, uuid, mp, ""); err != nil {
				return err
			}
			if req.Setup {
				// The wizard goes on to its folders even if nobody watched.
				_ = s.store.Update(func(st *store.State) error {
					if st.Setup != nil && !st.Setup.Done && st.Setup.Step <= store.SetupStepStorage {
						st.Setup.Step, st.Setup.VolumePath, st.Setup.StorageJob = store.SetupStepFolders, filepath.Clean(mp), ""
						st.Setup.Updated = time.Now()
					}
					return nil
				})
			}
			return nil
		})
		if req.Setup {
			_ = s.store.Update(func(st *store.State) error {
				if st.Setup != nil && !st.Setup.Done {
					st.Setup.StorageJob = snap.ID
					st.Setup.Updated = time.Now()
				}
				return nil
			})
		}
		return snap, nil
	})
}
