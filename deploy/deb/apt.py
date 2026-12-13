"""Build APT indexes from release packages, with optional local GPG signing."""
import argparse
import email.utils
import gzip
import hashlib
import io
from pathlib import Path
import shutil
import subprocess
import tarfile
import time


def control(deb):
    with deb.open('rb') as f:
        if f.read(8) != b'!<arch>\n':
            raise ValueError(deb)
        for expected in [b'debian-binary', b'control.tar.gz']:
            header = f.read(60)
            if header[:16].strip() != expected:
                raise ValueError(deb)
            length = int(header[48:58])
            data = f.read(length)
            f.read(length % 2)
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as archive:
        return archive.extractfile('./control').read().decode().strip()


def index(root, source, release, suite, architectures, key):
    dist = root / 'dists' / suite
    entries = []
    for arch in architectures:
        deb, = source.glob(f'agent-diagnostic_*ubuntu{release}_{arch}.deb')
        filename = 'pool/' + deb.name
        target = root / filename
        target.parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(deb, target)
        digest = hashlib.sha256(deb.read_bytes()).hexdigest()
        body = (control(deb) + f'\nFilename: {filename}\nSize: {deb.stat().st_size}\nSHA256: {digest}\n\n').encode()
        packages = dist / 'main' / ('binary-' + arch) / 'Packages'
        packages.parent.mkdir(exist_ok=True, parents=True)
        for path, data in [(packages, body), (packages.with_suffix('.gz'), gzip.compress(body, mtime=0))]:
            path.write_bytes(data)
            entries.append(f' {hashlib.sha256(data).hexdigest()} {len(data)} {path.relative_to(dist)}')
    text = ['Origin: Diagnosis', 'Label: Diagnosis', 'Suite: '+suite, 'Codename: '+suite,
            'Date: '+email.utils.formatdate(time.time(), usegmt=True),
            'Architectures: '+' '.join(architectures), 'Components: main', 'SHA256:', *entries]
    (dist / 'Release').write_text('\n'.join(text)+'\n')
    if key:
        for name, flag in [('InRelease', '--clearsign'), ('Release.gpg', '--detach-sign')]:
            subprocess.run(['gpg', '--batch', '--yes', '--armor', '--digest-algo', 'SHA256',
                            '--local-user', key, '--output', name, flag, 'Release'], cwd=dist, check=True)


parser = argparse.ArgumentParser()
parser.add_argument('source', type=Path)
parser.add_argument('root', type=Path)
parser.add_argument('--key')
opts = parser.parse_args()
for version, codename in [('12.04', 'precise'), ('22.04', 'jammy'), ('26.04', 'resolute')]:
    index(opts.root, opts.source, version, codename, ['amd64'] if version == '12.04' else ['amd64','arm64'], opts.key)
if opts.key:
    (opts.root/'diagnosis.gpg').write_bytes(subprocess.check_output(['gpg','--export',opts.key]))
