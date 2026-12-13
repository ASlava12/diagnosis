"""Cross-package static Linux binaries without running target executables."""
import hashlib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

sys.path.insert(0, 'deploy/deb')
from payload import hook, payload

out = Path('dist/release')
version = os.environ['VERSION']
if not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', version):
    raise ValueError('invalid version')
os.environ.setdefault('SOURCE_DATE_EPOCH', '1')
products = []
choices = []


def script(name, target, files):
    header = {
        'preinst': 'if [ "$1" -gt 1 ]; then set -- upgrade; else set -- install; fi',
        'postinst': 'if [ "$1" -gt 1 ]; then set -- configure upgrade; else set -- configure; fi',
        'prerm': '[ "$1" = 0 ] || exit 0\nset -- remove',
        'postrm': '[ "$1" = 0 ] || exit 0\nset -- remove',
    }[name]
    body = hook(name, target, files)
    return header + '\n' + body.replace('%', '%%')


def build(root, target, arch, binaries):
    files = payload(target, binaries)
    for name, (data, mode) in files.items():
        dest = root/'src'/name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(data)
        dest.chmod(mode)
    spec = root/'diagnosis.spec'
    spec.write_text(f"""%global __os_install_post %{{nil}}
%global _build_id_links none
%global _buildhost diagnosis
%global use_source_date_epoch_as_buildtime 1
%global clamp_mtime_to_source_date_epoch 1
%global _binary_payload w6.gzdio
Name: agent-diagnostic
Version: {version}
Release: 1.{target}
Summary: Read-only Linux diagnostics for MCP
License: LicenseRef-Unspecified
AutoReqProv: no
Requires: shadow-utils, systemd, /usr/bin/sha256sum, /usr/bin/getent, /usr/bin/flock, /usr/bin/awk, grep, sed

%description
Static read-only MCP agent with mandatory seccomp and separate collectors.

%install
mkdir -p %{{buildroot}}
cp -a {root}/src/usr %{{buildroot}}/

%pre
{script('preinst', target, files)}
%post
{script('postinst', target, files)}
%preun
{script('prerm', target, files)}
%postun
{script('postrm', target, files)}
%files
%defattr(-,root,root,-)
/usr/lib/diagnosis
/usr/lib/systemd/system/*
/usr/share/diagnosis
/usr/share/doc/agent-diagnostic
""")
    subprocess.run(['rpmbuild', '-bb', '--quiet', '--define', f'_topdir {root}',
                    '--target', arch, str(spec)], check=True)
    package, = (root/'RPMS'/arch).glob('*.rpm')
    shutil.copyfile(package, out/package.name)
    products.append(out/package.name)
    digest = hashlib.sha256(package.read_bytes()).hexdigest()
    choices.append(f'    {target}-{arch}) package={package.name}; digest={digest} ;;')


for goarch, arch in [('amd64', 'x86_64'), ('arm64', 'aarch64')]:
    binaries = {name: (out/f'{name}-linux-{goarch}').read_bytes()
                for name in ['agent-diagnostic', 'diagnosis-smart']}
    for target in ['el8', 'el9', 'el10']:
        with tempfile.TemporaryDirectory() as tmp:
            build(Path(tmp), target, arch, binaries)

offline = out/'diagnosis-offline.sh'
text = offline.read_text()
text = '\n'.join(line for line in text.splitlines() if not line.startswith('    el') or ') package=' not in line) + '\n'
marker = 'case "$os$version-$arch" in'
assert text.count(marker) == 1
offline.write_text(text.replace(marker, '\n'.join([marker, *choices])))
products.append(offline)
manifest = out/'SHA256SUMS'
lines = [line for line in manifest.read_text().splitlines() if not line.endswith(('.rpm', '  diagnosis-offline.sh'))]
lines.extend(f'{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}' for p in sorted(products))
manifest.write_text('\n'.join(lines)+'\n')
