"""Build classic gzip debs without depending on the host's dpkg version."""
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import tarfile
from sbom import write_sbom
from targets import SUITES, architectures, unit

dist = Path('dist')
out = dist / 'release'
out.mkdir(parents=True, exist_ok=True)
version = os.environ.get('VERSION', '0.10.0').removeprefix('v')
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
    data = gzip.compress(stream.getvalue(), compresslevel=6, mtime=epoch)
    # Normalize gzip OS byte across Python versions and build hosts.
    return data[:9] + b'\xff' + data[10:]

def member(name, data):
    header = f'{name:<16}{epoch:<12}{0:<6}{0:<6}{"100644":<8}{len(data):<10}`\n'
    assert len(header) == 60
    return header.encode() + data + (b'\n' if len(data) % 2 else b'')

packages = []

def package(target, arch, binaries):
    release = target.removeprefix('ubuntu')
    legacy = target in ('ubuntu12.04', 'ubuntu14.04')
    label = target.replace('ubuntu', 'Ubuntu ').replace('debian', 'Debian ')
    files = {f'usr/lib/diagnosis/{name}': (data, 0o755) for name, data in binaries.items()}
    for doc in [Path('README.md'), *Path('docs').glob('*.md')]:
        files['usr/share/doc/agent-diagnostic/'+str(doc)] = (doc.read_bytes(), 0o644)
    if legacy:
        for name in ['sysv','cron','collect']:
            files['usr/lib/diagnosis/'+name] = (Path('deploy/upstart',name).read_bytes(),0o755)
        files['usr/lib/diagnosis/upstart'] = (Path('deploy/upstart/agent-diagnostic.conf').read_bytes(), 0o644)
    else:
        for p in sorted(Path('deploy/security').glob('diagnosis.*')):
            if p.suffix in ('.apparmor','.te','.fc'):
                files['usr/share/diagnosis/security/'+p.name] = (p.read_bytes(),0o644)
        policy = Path('deploy/security/policy').read_text().replace('@COMMON@',Path('deploy/deb/common').read_text()).replace('@RELEASE@',release)
        files['usr/lib/diagnosis/policy'] = (policy.encode(),0o755)
        if target == 'ubuntu16.04':
            files['usr/lib/tmpfiles.d/diagnosis.conf'] = (Path('deploy/deb/tmpfiles.conf').read_bytes(), 0o644)
        for p in Path('deploy/systemd').iterdir():
            if p.suffix in ('.service', '.timer'):
                files[('usr/' if target in ('ubuntu24.04', 'ubuntu26.04', 'debian13') else '')+'lib/systemd/system/'+p.name] = (unit(target, p),0o644)
        files['usr/share/doc/agent-diagnostic/devices.conf.example'] = (Path('deploy/systemd/devices.conf.example').read_bytes().replace(b'/usr/local/bin/', b'/usr/lib/diagnosis/'),0o644)
    files['usr/lib/diagnosis/admin'] = (admin.encode(),0o755)
    manifest = ''.join(f'{hashlib.sha256(data).hexdigest()}  /{name}\n' for name,(data,_) in sorted(files.items()) if not name.startswith("usr/share/doc/"))
    files['usr/lib/diagnosis/manifest.sha256'] = (manifest.encode(),0o644)
    ver = f'{version}-1+{target}'
    control = f"""Package: agent-diagnostic
Version: {ver}
Architecture: {arch}
Section: admin
Priority: optional
Maintainer: Diagnosis maintainers <noreply@users.noreply.github.com>
Installed-Size: {sum(len(b) for b, _ in files.values()) // 1024 + 16}
Depends: coreutils, passwd, diffutils, util-linux
Description: Read-only diagnostic MCP service for {label}
 Static Go daemon with mandatory Linux seccomp filtering on all threads.
"""
    metadata = {'control': (control.encode(), 0o644)}
    for script in ('preinst','postinst', 'prerm', 'postrm'):
        data = Path('deploy/deb',script).read_text().replace('@COMMON@',Path('deploy/deb/common').read_text()).replace('@RELEASE@', release).replace('@PATHS@',' '.join(sorted(files)))
        metadata[script] = (data.encode(), 0o755)
    path = out / f'agent-diagnostic_{ver}_{arch}.deb'
    path.write_bytes(b'!<arch>\n'+member('debian-binary',b'2.0\n')+member('control.tar.gz',archive(metadata))+member('data.tar.gz',archive(files)))
    products.append(path)
    digest = hashlib.sha256(path.read_bytes()).hexdigest()
    packages.append(f'    {target}-{arch}) package={path.name}; digest={digest} ;;')

admin = Path('deploy/deb/admin').read_text().replace('@COMMON@',Path('deploy/deb/common').read_text().replace('@RELEASE@','admin'))
admin_path = out/'diagnosis-admin.sh'
admin_path.write_text(admin)
admin_path.chmod(0o755)
products.append(admin_path)

def standalone():
    files = {'usr/local/bin/'+n: None for n in ('agent-diagnostic','diagnosis-smart')}
    for p in sorted(Path('deploy/systemd').iterdir()):
        if p.suffix in ('.service','.timer'):
            files['etc/systemd/system/'+p.name] = p
    common = Path('deploy/deb/common').read_text().replace('@RELEASE@','systemd')
    script = Path('deploy/deb/standalone').read_text()
    checks = []
    for arch in ['amd64','arm64']:
        checks.append(f'if [ "$arch" = {arch} ]; then')
        for name in ['agent-diagnostic','diagnosis-smart']:
            binary = dist/f'{name}-linux-{arch}'
            checks.append(f'    echo "{hashlib.sha256(binary.read_bytes()).hexdigest()}  {binary.name}" | sha256sum -c -')
        checks.append('fi')
    script = script.replace('@HASHES@','\n'.join(checks)).replace('@UPGRADE@',Path('deploy/deb/upgrade').read_text()).replace('@ADMIN@',admin)
    copy, discard = [], []
    files['usr/local/sbin/uninstall-diagnosis'] = 'uninstall'
    for name,p in files.items():
        key=Path(name).name
        if p=='uninstall':
            copy.append(f'install -m 755 "$state/uninstall" /{name}')
        elif p is None:
            copy.append(f'install -m 755 "{key}-linux-$arch" /{name}')
        else:
            copy.extend([f"cat >/{name} <<'END_UNIT'",p.read_text().rstrip(),'END_UNIT',f'chmod 644 /{name}'])
        copy.append(f'record /{name} {key}')
        discard.append(f'discard /{name} {key}')
    for hook in ['preinst','postinst','prerm','postrm']:
        script=script.replace('@'+hook.upper()+'@',Path('deploy/deb',hook).read_text())
    script=script.replace('@COMMON@',common).replace('@RELEASE@','systemd').replace('@PATHS@',' '.join(files)).replace('@COPY@','\n'.join(copy)).replace('@DISCARD@','\n'.join(discard))
    script=script.replace('"/lib/systemd/system/$unit"','"/etc/systemd/system/$unit"')
    path=out/'install-diagnosis.sh'
    path.write_text(script)
    path.chmod(0o755)
    products.append(path)

standalone()

for arch in ('amd64','arm64'):
    binaries = {}
    for name in ('agent-diagnostic','diagnosis-smart'):
        src = dist / f'{name}-linux-{arch}'
        binaries[name] = src.read_bytes()
        dest = out / src.name
        dest.write_bytes(binaries[name])
        dest.chmod(0o755)
        products.append(dest)
    for target in SUITES:
        if arch in architectures(target):
            package(target, arch, binaries)
offline = out/'diagnosis-offline.sh'
offline.write_text(Path('deploy/deb/offline').read_text().replace('@PACKAGES@', '\n'.join(packages)))
offline.chmod(0o755)
products.append(offline)
inventory = out/'diagnosis.cdx.json'
write_sbom(inventory, [p for p in products if '-linux-' in p.name], version)
products.append(inventory)
(out/'SHA256SUMS').write_text(''.join(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n' for p in sorted(products)))
