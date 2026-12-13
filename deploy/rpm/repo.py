"""Publish signed copies from an authenticated release to a local repository tree."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile


def rpm_header(data):
    # The signature header follows the 96-byte lead. Only it is padded to 8 bytes.
    def end(start):
        if data[start:start+8] != bytes.fromhex('8eade80100000000'):
            raise ValueError('invalid RPM header')
        entries, size = struct.unpack_from('>II', data, start + 8)
        stop = start + 16 + 16 * entries + size
        if stop >= len(data):
            raise ValueError('truncated RPM')
        return stop
    start = (end(96) + 7) & ~7
    return data[start:end(start)]


def run(*cmd, **kwargs):
    subprocess.run(cmd, check=True, **kwargs)


def container(work, *cmd):
    user = ['--user', f'{os.getuid()}:{os.getgid()}'] if cmd[0] == 'createrepo_c' else []
    run('docker', 'run', '--rm', *user, '--network', 'none', '-v', f'{work.resolve()}:/repo',
        '-w', '/repo', 'diagnosis-rpmbuild:bookworm', *cmd)


def publish(source, root, key):
    if not re.fullmatch('[A-F0-9]{40}', key):
        raise ValueError('supply the complete signing fingerprint')
    sums = {}
    for line in (source/'SHA256SUMS').read_text().splitlines():
        digest, name = line.split('  ')
        if name.endswith('.rpm'):
            sums[name] = digest
    gpg = ['gpg', '--batch', '--yes', '--local-user', key, '--digest-algo', 'SHA256']
    public = subprocess.check_output([*gpg, '--armor', '--export', key])
    if not public:
        raise ValueError('missing public key')
    root.mkdir(parents=True, exist_ok=True)
    (root/'diagnosis.asc').write_bytes(public)
    for el in ['8', '9', '10']:
        for arch in ['aarch64', 'x86_64']:
            package, = source.glob(f'agent-diagnostic-*.el{el}.{arch}.rpm')
            data = package.read_bytes()
            if hashlib.sha256(data).hexdigest() != sums[package.name]:
                raise ValueError(f'checksum mismatch for {package}')
            dest = root/el/arch
            dest.mkdir(parents=True, exist_ok=True)
            with tempfile.TemporaryDirectory(dir=root) as tmp:
                work = Path(tmp)
                (work/'key.asc').write_bytes(public)
                (work/'package.rpm').write_bytes(data)
                header = rpm_header(data)
                run(*gpg, '--detach-sign', '--output', str(work/'signature'), input=header)
                # rpmsign must request exactly the bytes signed by the host.
                (work/'attach').write_text('set -eu\ncat >request\nsha256sum -c digest\ncp signature "$1"\n')
                (work/'digest').write_text(hashlib.sha256(header).hexdigest()+'  request\n')
                container(work, 'sh', '-ec', '''
                    rpmkeys --import key.asc
                    rpmsign --define "_gpg_name external" \\
                        --define "__gpg_sign_cmd /bin/sh sh /repo/attach %{__signature_filename}" \\
                        --addsign package.rpm
                    rpmkeys --checksig --verbose package.rpm >verification
                    grep 'RSA/SHA256 Signature.*: OK' verification
                ''')
                signed = work/'package.rpm'
                if rpm_header(signed.read_bytes()) != header:
                    raise ValueError('signed header changed')
                shutil.copyfile(signed, dest/package.name)
            container(dest, 'createrepo_c', '--quiet', '--checksum', 'sha256', '.')
            metadata = dest/'repodata/repomd.xml'
            run(*gpg, '--armor', '--detach-sign', str(metadata))
            run('gpg', '--batch', '--verify', str(metadata)+'.asc', str(metadata))


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('source', type=Path)
    parser.add_argument('root', type=Path)
    parser.add_argument('--key', required=True)
    args = parser.parse_args()
    publish(args.source, args.root, args.key)
