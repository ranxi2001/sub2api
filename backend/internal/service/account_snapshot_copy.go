package service

// CopySchedulerSnapshot keeps the decoded master private. Fork candidate
// filters may update nested credentials/Extra and allowed-model slices, so a
// plain struct copy is insufficient even after the model-limit COW fix.
func (a *Account) CopySchedulerSnapshot() Account {
	copy := *a
	copy.Credentials = cloneSchedulerSnapshotMap(a.Credentials)
	copy.Extra = cloneSchedulerSnapshotMap(a.Extra)
	copy.GroupIDs = append([]int64(nil), a.GroupIDs...)
	copy.AccountGroups = append([]AccountGroup(nil), a.AccountGroups...)
	for i := range copy.AccountGroups {
		copy.AccountGroups[i].AllowedModels = append([]string(nil), a.AccountGroups[i].AllowedModels...)
	}
	copy.preparedMapping = nil
	copy.modelMappingCache = nil
	copy.headerOverrideCache = nil
	lock := mappingLock(mapPtr(a.Credentials))
	lock.Lock()
	cached := a.modelMappingCache
	lock.Unlock()
	if cached != nil {
		snapshot := *cached
		snapshot.credentials = mapPtr(copy.Credentials)
		raw, _ := copy.Credentials["model_mapping"].(map[string]any)
		snapshot.raw = mapPtr(raw)
		snapshot.length = len(raw)
		snapshot.signature = modelMappingSignature(raw)
		copy.modelMappingCache = &snapshot
	}
	return copy
}

func cloneSchedulerSnapshotMap(source map[string]any) map[string]any {
	if source == nil {
		return nil
	}
	copy := make(map[string]any, len(source))
	for key, value := range source {
		copy[key] = cloneSchedulerSnapshotValue(value)
	}
	return copy
}

// Snapshot maps have already passed JSON decoding; only JSON maps/slices need
// recursive copying. Scalars are immutable and safe to reuse.
func cloneSchedulerSnapshotValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return cloneSchedulerSnapshotMap(v)
	case []any:
		copy := make([]any, len(v))
		for i, child := range v {
			copy[i] = cloneSchedulerSnapshotValue(child)
		}
		return copy
	default:
		return value
	}
}
