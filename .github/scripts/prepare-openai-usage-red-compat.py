#!/usr/bin/env python3
"""Add only missing zero-value usage storage to an exact historical RED blob."""
import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path

TARGET = 'backend/internal/service/openai_gateway_service.go'
FIELDS = (
    ('CacheCreation5mTokens', 'int `json:"cache_creation_5m_tokens,omitempty"`'),
    ('CacheCreation1hTokens', 'int `json:"cache_creation_1h_tokens,omitempty"`'),
    ('CacheCreation30mInputTokens', 'int `json:"cache_creation_30m_input_tokens,omitempty"`'),
    ('CacheCreation12hInputTokens', 'int `json:"cache_creation_12h_input_tokens,omitempty"`'),
    ('cacheCreationInputTokensPresent', 'bool'),
)


def blob(data):
    return hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()


def prepare_retired_borrow(tree):
    """Only old-source RED trees need the removed, disabled registration seam."""
    service = Path(tree) / 'backend/internal/service'
    if (service / 'astra_ticket_lifecycle.go').exists():
        return {'created': False, 'reason': 'historical implementation present'}
    paths = ('openai_gateway_service.go', 'openai_plugin_transport.go', 'openai_ws_forwarder_v2.go', 'account_test_service.go')
    source = '\n'.join((service / p).read_text() for p in paths if (service / p).exists())
    declarations = []
    if 'AstraTicketLifecycle' in source:
        declarations.append('type AstraTicketLifecycle interface{}\n')
    if 'UnifiedAstraTicketsEnabled' in source:
        declarations.append('func (*OpenAIGatewayService) UnifiedAstraTicketsEnabled(context.Context) bool { return false }\n')
    for name in ('AstraSetupStatus', 'AstraGatewayTestResult'):
        if name in source:
            declarations.append('type ' + name + ' struct{}\n')
    if not declarations:
        return {'created': False, 'reason': 'candidate has no borrowed route references'}
    target = service / 'retired_astra_red_compat.go'
    text = ('package service\n' + ('import "context"\n' if 'UnifiedAstraTicketsEnabled' in source else '') +
            '// Disposable historical RED only. No runtime borrower is installed.\n' + ''.join(declarations))
    if target.exists():
        if target.read_text() != text:
            raise ValueError('unexpected existing retired borrow compatibility declarations')
        return {'created': False, 'reason': 'identical compatibility already prepared'}
    with target.open('x') as output:
        output.write(text)
    return {'created': True, 'path': str(target), 'sha1': blob(text.encode()),
            'behavior': 'borrowing disabled; target policy and assertions unchanged'}



def prepare(tree, baseline):
    tree = Path(tree)
    original = subprocess.check_output(['git', '-C', str(tree), 'show', baseline + ':' + TARGET])
    path = tree / TARGET
    if path.read_bytes() != original:
        raise ValueError('historical usage source is not the exact baseline blob')
    result = original
    layers = []
    for struct, fields in [('OpenAIUsage', FIELDS), ('OpenAIForwardResult', (
            ('WanBilledSeconds', 'float64'), ('WanBaseCost', '*float64'), ('SLAExcluded', 'bool'),
            ('wsReplayOutputsComplete', 'bool'))), ('OpenAIGatewayService', (
            ('modelAvailabilityDiagCache', 'modelAvailabilityDiagnosisCache'),))]:
        match = re.search(rb'^type ' + struct.encode() + rb' struct \{\n(.*?)^\}', result, re.M | re.S)
        if not match:
            raise ValueError('historical layout not found: ' + struct)
        additions = b''.join(('\t' + name + ' ' + declaration + '\n').encode()
            for name, declaration in fields if not re.search(rb'^\s*' + name.encode() + rb'\s', match[1], re.M))
        position = match.start(1)
        result = result[:position] + additions + result[position:]
        layers.append(additions.decode())
    restored = result
    for layer in reversed(layers):
        if layer:
            restored = restored.replace(layer.encode(), b'', 1)
    if restored != original:
        raise ValueError('historical executable bytes changed')
    path.write_bytes(result)
    return {'baseline': baseline, 'path': TARGET, 'baseline_blob': blob(original),
            'overlay_blob': blob(result), 'added_storage': layers,
            'historical_bytes_preserved': True, 'retired_borrow': prepare_retired_borrow(tree)}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('tree')
    parser.add_argument('baseline', nargs='?')
    parser.add_argument('--retired-borrow-only', action='store_true')
    args = parser.parse_args()
    if not args.retired_borrow_only and not args.baseline:
        parser.error("baseline required for usage compatibility")
    result = prepare_retired_borrow(args.tree) if args.retired_borrow_only else prepare(args.tree, args.baseline)
    print(json.dumps(result, indent=2))
