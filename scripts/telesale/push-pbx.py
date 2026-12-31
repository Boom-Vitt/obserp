#!/usr/bin/env python3
"""Push a local PBX recording and JSON CDR to obserp without a listener."""
import argparse
import json
import os
from pathlib import Path
from bridge import Ingest, private_config


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', type=Path, required=True)
    parser.add_argument('--cdr', type=Path, required=True)
    parser.add_argument('--audio', type=Path, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    cdr = json.loads(args.cdr.read_text())
    metadata = {key: cdr[key] for key in ('number', 'direction', 'started_at', 'ended_at', 'consent')}
    if cdr.get('call_id'):
        metadata['call_id'] = cdr['call_id']
    metadata.update(kind='recording', source='pbx')
    if metadata['consent'] != 'given':
        raise ValueError('Do not upload a recording without documented consent.')
    result = Ingest(private_config(args.config)).send(metadata, args.audio)
    if not result.get('accepted'):
        raise RuntimeError('Recording was not accepted.')
    print('PBX recording staged. The signed-in agent links it at the desk.')


if __name__ == '__main__':
    main()
