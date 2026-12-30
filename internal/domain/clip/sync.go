package clip

import (
	"context"
	"sort"
	"time"
)

// TombstoneRetention bounds how long deletion tombstones are retained.
const TombstoneRetention = 90 * 24 * time.Hour

// MergeClips merges local and remote Clips by content hash without tombstones.
func MergeClips(local, remote []Clip) []Clip {
	merged, _ := MergeSnapshot(local, nil, remote, nil, time.Time{})
	return merged
}

// MergeSnapshot merges local and remote Clips and deletion tombstones by
// content hash.
//   - Newer UpdatedAt wins (local breaks ties).
//   - Pinned is preserved via logical OR.
//   - Non-empty OCRText, local ID, local MediaPath, and local FilePath are preserved.
//   - Tombstones take the newest DeletedAt timestamp across devices.
//   - A Clip with UpdatedAt <= DeletedAt is excluded (prevents resurrection).
//   - A Clip re-captured with UpdatedAt > DeletedAt wins and clears its tombstone.
//   - When now is non-zero, tombstones older than TombstoneRetention are pruned.
func MergeSnapshot(
	local []Clip,
	localDeleted map[string]time.Time,
	remote []Clip,
	remoteDeleted map[string]time.Time,
	now time.Time,
) ([]Clip, map[string]time.Time) {
	deleted := make(map[string]time.Time, len(localDeleted)+len(remoteDeleted))
	for h, ts := range localDeleted {
		if h == "" || ts.IsZero() {
			continue
		}
		deleted[h] = ts.UTC()
	}
	for h, ts := range remoteDeleted {
		if h == "" || ts.IsZero() {
			continue
		}
		u := ts.UTC()
		if prev, ok := deleted[h]; !ok || u.After(prev) {
			deleted[h] = u
		}
	}

	byHash := make(map[string]Clip, len(local)+len(remote))
	for _, lc := range local {
		byHash[lc.Hash] = lc
	}
	for _, rc := range remote {
		existing, ok := byHash[rc.Hash]
		if !ok {
			byHash[rc.Hash] = rc
			continue
		}
		winner := existing
		loser := rc
		if rc.UpdatedAt.After(existing.UpdatedAt) {
			winner = rc
			loser = existing
		}
		// Always preserve local ID to prevent churn in local bbolt keys.
		if existing.ID != "" {
			winner.ID = existing.ID
		}
		// Union Pinned so pinning on either device is never lost.
		winner.Pinned = existing.Pinned || rc.Pinned
		// Keep non-empty OCRText and OCRBlocks if winner lacks them.
		if winner.OCRText == "" && loser.OCRText != "" {
			winner.OCRText = loser.OCRText
		}
		if len(winner.OCRBlocks) == 0 && len(loser.OCRBlocks) > 0 {
			winner.OCRBlocks = append([]OCRBlock(nil), loser.OCRBlocks...)
		}
		// Prefer existing local MediaPath when available.
		if existing.MediaPath != "" {
			winner.MediaPath = existing.MediaPath
		} else if rc.MediaPath != "" {
			winner.MediaPath = rc.MediaPath
		}
		// Preserve local FilePath (remote snapshot omits machine-local paths).
		if existing.FilePath != "" {
			winner.FilePath = existing.FilePath
		}
		// Keep earliest CreatedAt when both are set.
		if !loser.CreatedAt.IsZero() && (winner.CreatedAt.IsZero() || loser.CreatedAt.Before(winner.CreatedAt)) {
			winner.CreatedAt = loser.CreatedAt
		}
		// Keep newest non-zero UploadedAt across local/remote merge.
		if !loser.UploadedAt.IsZero() && (winner.UploadedAt.IsZero() || loser.UploadedAt.After(winner.UploadedAt)) {
			winner.UploadedAt = loser.UploadedAt
		}
		byHash[rc.Hash] = winner
	}

	merged := make([]Clip, 0, len(byHash))
	for h, c := range byHash {
		if delAt, isDeleted := deleted[h]; isDeleted {
			if !c.UpdatedAt.After(delAt) {
				continue
			}
			// Clip was re-captured after deletion; drop the stale tombstone.
			delete(deleted, h)
		}
		merged = append(merged, c)
	}

	if !now.IsZero() {
		cutoff := now.UTC().Add(-TombstoneRetention)
		for h, ts := range deleted {
			if ts.Before(cutoff) {
				delete(deleted, h)
			}
		}
	}

	sort.Slice(merged, func(i, j int) bool {
		if !merged[i].UpdatedAt.Equal(merged[j].UpdatedAt) {
			return merged[i].UpdatedAt.After(merged[j].UpdatedAt)
		}
		return merged[i].ID < merged[j].ID
	})
	return merged, deleted
}

// Sync pulls the remote Sync Snapshot, merges it with local Clip History and
// deletion tombstones, persists merged Clips and deletions locally, prunes
// according to the active retention policy, and pushes the compacted snapshot
// back when pushAfterMerge is true.
func (s *Service) Sync(ctx context.Context, pushAfterMerge bool) error {
	if s.store == nil {
		return ErrNotConfigured
	}
	if s.syncer == nil {
		return ErrNotConfigured
	}

	var (
		remote        []Clip
		remoteDeleted map[string]time.Time
		err           error
	)
	if ss, ok := s.syncer.(SnapshotSyncer); ok {
		remote, remoteDeleted, err = ss.PullSnapshotWithTombstones(ctx)
	} else {
		remote, err = s.syncer.PullSnapshot(ctx)
	}
	if err != nil {
		return err
	}

	local, err := s.store.List(ctx, Filter{})
	if err != nil {
		return err
	}

	tsStore, hasTS := s.store.(TombstoneStore)
	var localDeleted map[string]time.Time
	if hasTS {
		localDeleted, err = tsStore.ListTombstones(ctx)
		if err != nil {
			return err
		}
	}

	now := s.now().UTC()
	merged, mergedDeleted := MergeSnapshot(local, localDeleted, remote, remoteDeleted, now)

	// Remove any local Clips that were tombstoned on another device.
	for _, lc := range local {
		delAt, ok := mergedDeleted[lc.Hash]
		if ok && !lc.UpdatedAt.After(delAt) {
			if td, ok := s.store.(timedDeleter); ok {
				if err := td.DeleteAt(ctx, lc.ID, delAt); err != nil {
					return err
				}
			} else if err := s.store.Delete(ctx, lc.ID); err != nil {
				return err
			}
		}
	}

	// Persist merged Clips and ensure IDs exist for newly pulled ones.
	for _, c := range merged {
		if err := s.SaveMerged(ctx, c); err != nil {
			return err
		}
	}

	// Persist merged tombstones and clear any that were pruned or superseded.
	if hasTS {
		if len(mergedDeleted) > 0 {
			if err := tsStore.PutTombstones(ctx, mergedDeleted); err != nil {
				return err
			}
		}
		for h := range localDeleted {
			if _, keep := mergedDeleted[h]; !keep {
				if err := tsStore.DeleteTombstone(ctx, h); err != nil {
					return err
				}
			}
		}
	}

	if _, err := s.store.Prune(ctx, s.currentPolicy(), now); err != nil {
		return err
	}

	if !pushAfterMerge {
		return nil
	}

	finalClips, err := s.store.List(ctx, Filter{})
	if err != nil {
		return err
	}
	if ss, ok := s.syncer.(SnapshotSyncer); ok {
		var finalDeleted map[string]time.Time
		if hasTS {
			finalDeleted, err = tsStore.ListTombstones(ctx)
			if err != nil {
				return err
			}
		} else {
			finalDeleted = mergedDeleted
		}
		return ss.PushSnapshotWithTombstones(ctx, finalClips, finalDeleted)
	}
	return s.syncer.PushSnapshot(ctx, finalClips)
}

type forceRewriter interface {
	ForceRewriteSnapshot(ctx context.Context, clips []Clip, deleted map[string]time.Time) error
}

// ForcePushSnapshot overwrites the remote Sync Snapshot from local Clip History
// and tombstones without pulling or merging remote data first. Used by
// encryption boundary transitions and forgotten-passphrase recovery resets.
func (s *Service) ForcePushSnapshot(ctx context.Context) error {
	if s.store == nil || s.syncer == nil {
		return ErrNotConfigured
	}
	clips, err := s.store.List(ctx, Filter{})
	if err != nil {
		return err
	}
	var deleted map[string]time.Time
	if tsStore, hasTS := s.store.(TombstoneStore); hasTS {
		deleted, err = tsStore.ListTombstones(ctx)
		if err != nil {
			return err
		}
	}
	if fr, ok := s.syncer.(forceRewriter); ok {
		return fr.ForceRewriteSnapshot(ctx, clips, deleted)
	}
	if ss, ok := s.syncer.(SnapshotSyncer); ok {
		return ss.PushSnapshotWithTombstones(ctx, clips, deleted)
	}
	return s.syncer.PushSnapshot(ctx, clips)
}
