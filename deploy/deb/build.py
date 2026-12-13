"""Build classic gzip debs without depending on the host's dpkg version."""
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import tarfile

dist = Path('dist')
out = dist / 'release'
out.mkdir(parents=True, exist_ok=True)
version = os.environ.get('VERSION', '0.5.0').removeprefix('v')
if not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', version):
    raise ValueError('expected version x.y.z')
epoch = int(os.environ.get('SOURCE_DATE_EPOCH', '0'))
products = []

def archive(files):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode='w', format=tarfile.GNU_FORMAT) as tar:
        directories = {str(d) for path in files for d in Path(path).parents if str(d) != '.'}
        for directory in sorted(directories):
            info = tarfile.TarInfo('./' + directory + '/')
            info.type = tarfile.DIRTYPE
            info.mode = 0o755
            info.mtime = epoch
            info.uname = info.gname = 'root'
            tar.addfile(info)
        for path, (data, mode) in sorted(files.items()):
            info = tarfile.TarInfo('./' + path)
            info.size = len(data)
            info.mtime = epoch
            info.mode = mode
            info.uname = info.gname = 'root'
            tar.addfile(info, io.BytesIO(data))
    return gzip.compress(stream.getvalue(), compresslevel=6, mtime=epoch)

def member(name, data):
    header = f'{name:<16}{epoch:<12}{0:<6}{0:<6}{"100644":<8}{len(data):<10}`\n'
    assert len(header) == 60
    return header.encode() + data + (b'\n' if len(data) % 2 else b'')

def package(release, arch, binaries):
    legacy = release == '12.04'
    files = {f'usr/lib/diagnosis/{name}': (data, 0o755) for name, data in binaries.items()}
    for doc in [Path('README.md'), *Path('docs').glob('*.md')]:
        files['usr/share/doc/agent-diagnostic/'+str(doc)] = (doc.read_bytes(), 0o644)
    if legacy:
        files['etc/init/agent-diagnostic.conf'] = (Path('deploy/upstart/agent-diagnostic.conf').read_bytes(), 0o644)
    else:
        for p in Path('deploy/systemd').iterdir():
            if p.suffix in ('.service', '.timer'):
                files[('usr/' if release=='26.04' else '')+'lib/systemd/system/'+p.name] = (p.read_bytes().replace(b'/usr/local/bin/',b'/usr/lib/diagnosis/'),0o644)
        files['usr/lib/sysusers.d/diagnosis.conf'] = (Path('deploy/sysusers/diagnosis.conf').read_bytes(),0o644)
        files['usr/share/doc/agent-diagnostic/devices.conf.example'] = (Path('deploy/systemd/devices.conf.example').read_bytes().replace(b'/usr/local/bin/', b'/usr/lib/diagnosis/'),0o644)
    ver = f'{version}-1+ubuntu{release}'
    control = f"""Package: agent-diagnostic
Version: {ver}
Architecture: {arch}
Section: admin
Priority: optional
Maintainer: Diagnosis maintainers <noreply@users.noreply.github.com>
Installed-Size: {sum(len(b) for b, _ in files.values()) // 1024 + 16}
Depends: coreutils, passwd
Description: Read-only diagnostic MCP service for Ubuntu {release}
 Static Go daemon with mandatory Linux seccomp TSYNC (kernel 3.17+).
 Stock Ubuntu 12.04 kernels require an upgrade. No unsafe fallback.
"""
    metadata = {'control': (control.encode(), 0o644)}
    for script in ('postinst', 'prerm', 'postrm'):
        data = Path('deploy/deb',script).read_text().replace('@RELEASE@', release)
        metadata[script] = (data.encode(), 0o755)
    if legacy:
        metadata['conffiles'] = (b'/etc/init/agent-diagnostic.conf\n',0o644)
    path = out / f'agent-diagnostic_{ver}_{arch}.deb'
    path.write_bytes(b'!<arch>\n'+member('debian-binary',b'2.0\n')+member('control.tar.gz',archive(metadata))+member('data.tar.gz',archive(files)))
    products.append(path)

for arch in ('amd64','arm64'):
    binaries = {}
    for name in ('agent-diagnostic','diagnosis-smart'):
        src = dist / f'{name}-linux-{arch}'
        binaries[name] = src.read_bytes()
        dest = out / src.name
        dest.write_bytes(binaries[name])
        dest.chmod(0o755)
        products.append(dest)
    for release in ('12.04','22.04','26.04'):
        if release=='12.04' and arch!='amd64':
            continue
        package(release,arch,binaries)
(out/'SHA256SUMS').write_text(''.join(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n' for p in sorted(products)))
