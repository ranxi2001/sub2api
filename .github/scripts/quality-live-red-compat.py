"""Preserve additive APIs while restoring the original quality boundary behavior."""
import pathlib
import re
import sys

candidate = pathlib.Path(sys.argv[1]).read_text()
target = pathlib.Path('backend/internal/service/quality_supported_models.go')
original = target.read_text()
for name in ['qualityAccountAllowsModel', 'eligibleQualityModels']:
    match = re.search(r'^func (?:\([^\n]+\) )?' + name + r'\(', candidate, re.M)
    end = re.search(r'^}', candidate[match.start():], re.M)
    original += '\n' + candidate[match.start():match.start() + end.end()] + '\n'
if 'infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"' not in original:
    original = original.replace('import (', 'import (\n\tinfraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"', 1)
target.write_text(original)

# The candidate's metadata resolver also fills an audio capability bit. The
# historical list implementation ignores it; retain storage for that caller.
descriptor = target.with_name('openai_codex_models_service.go')
source = descriptor.read_text()
anchor = 'type codexModelMetadataOverride struct {\n'
if source.count(anchor) != 1:
    raise SystemExit('historical descriptor declaration missing or ambiguous')
descriptor.write_text(source.replace(anchor, anchor + '\taudioInput bool\n', 1))

# The current caller/tests reference additive catalog constants introduced by
# v0.2.26. Preserve their declarations only; the pinned quality selection and
# manifest implementations above remain historical, so the RED assertions must
# still fail for their original behavioral reasons.
candidate_descriptor = pathlib.Path(sys.argv[1]).with_name('openai_codex_models_service.go').read_text()
source = descriptor.read_text()
for name in ['deepSeekDefaultReasoningEffort', 'ImageInputModelsExtraKey']:
    declaration = re.search(r'^const ' + name + r' = "[^"\n]+"$', candidate_descriptor, re.M)
    if declaration is None:
        raise SystemExit(f'candidate catalog constant missing: {name}')
    if re.search(r'^const ' + name + r'\b', source, re.M):
        raise SystemExit(f'historical catalog unexpectedly defines {name}')
    source += '\n' + declaration.group(0) + '\n'
descriptor.write_text(source)

# Add storage only for current ETag callers; historical quality behavior stays pinned.
source = descriptor.read_text()
anchor = "type OpenAIModelsResponse struct {\n"
if source.count(anchor) != 1: raise SystemExit("historical models response missing")
descriptor.write_text(source.replace(anchor, anchor + "\tsourceETags []string\n", 1))
