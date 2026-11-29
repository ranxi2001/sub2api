#!/usr/bin/env python3
"""Keep additive image receipt types available in the older Free Fast overlays.

Only extend exact historical DTO declarations. Never copy candidate billing or
snapshot producers: the original Free Fast business RED remains unchanged.
"""
import pathlib
import subprocess
import sys

phase, baseline = sys.argv[1:]
if phase == 'usage':
    name = 'backend/internal/service/usage_log.go'
    marker = 'type UsageLog struct {'
    # Omit nil just as the pre-snapshot DTO did; persistence RED must reach
    # its original missing-snapshot assertion, not a later JSON null mismatch.
    addition = ('\n\tCustomerCostDetails *CustomerCostDetails `json:"CustomerCostDetails,omitempty"`\n'
                '\tProcurementCostSnapshot *ProcurementCostSnapshot `json:"ProcurementCostSnapshot,omitempty"`\n')
elif phase == 'admin-usage':
    name = 'backend/internal/handler/dto/types.go'
    marker = 'type AdminUsageLog struct {'
    addition = '\n\tProcurementCostSnapshot *service.ProcurementCostSnapshot `json:"procurement_cost_snapshot,omitempty"`\n'
elif phase == 'cache':
    name = 'backend/internal/service/customer_cost_details.go'
    marker = 'type CustomerCostDetails struct {'
    # New image snapshot fixtures compile in the same package even when only
    # the historical cache-price oracle runs. Add their DTO fields without
    # backporting either the cache-price producer or UltraFast behavior.
    addition = ('\n\tImageMinimumCharge float64 `json:"image_minimum_charge,omitempty"`\n'
                '\tImageMinimumChargeAdjustment float64 `json:"image_minimum_charge_adjustment,omitempty"`\n'
                '\tProbePenalty *ProbePenaltyReceipt `json:"probe_penalty,omitempty"`\n'
                '\tFreeUltrafast bool `json:"free_ultrafast,omitempty"`\n'
                '\tCacheCostDetails []CustomerCacheCostDetail `json:"cache_cost_details,omitempty"`\n')
else:
    raise SystemExit('unsupported overlay')
path = pathlib.Path(name)
old = subprocess.check_output(['git', 'show', f'{baseline}:{name}'])
assert path.read_bytes() == old, f'expected exact historical declaration: {name}'
assert old.count(marker.encode()) == 1
new = old.replace(marker.encode(), (marker + addition).encode(), 1)
# The independent v0.2.26 response-model DTO assertions compile in the
# same package. Preserve only that additive field/method, never cost producers.
if phase == 'admin-usage':
    new = new.replace(b'type UsageLog struct {', b'type UsageLog struct {\n\tResponseModel *string `json:"response_model,omitempty"`\n', 1)
    mapper = pathlib.Path('backend/internal/handler/dto/mappers.go')
    original_mapper = subprocess.check_output(['git', 'show', f'{baseline}:{mapper}'])
    assert mapper.read_bytes() == original_mapper
    candidate_mapper = subprocess.check_output(['git', 'show', f'HEAD:{mapper}'], text=True)
    import re
    match = re.search(r'^func \(u \*UsageLog\) ApplyResponseModel\(', candidate_mapper, re.M)
    assert match is not None
    end = candidate_mapper.index('\n}', match.start()) + 2
    mapper.write_bytes(original_mapper + b'\n' + candidate_mapper[match.start():end].encode() + b'\n')
path.write_bytes(new)
print(f'image receipt DTO compatibility phase={phase} baseline={baseline} path={name}; producers and selected tests unchanged')
