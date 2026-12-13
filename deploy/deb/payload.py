"""Shared files and lifecycle hooks for native Linux packages."""
import hashlib
from pathlib import Path
from targets import unit

ready = Path('deploy/deb/ready').read_text()
admin = Path('deploy/deb/admin').read_text().replace('@READY@', ready).replace('@COMMON@',Path('deploy/deb/common').read_text().replace('@RELEASE@','admin'))


def hook(script, target, files):
    return (Path('deploy/deb', script).read_text()
            .replace('@COMMON@', Path('deploy/deb/common').read_text())
            .replace('@RELEASE@', target.removeprefix('ubuntu'))
            .replace('@PATHS@', ' '.join(sorted(files))))


def payload(target, binaries):
    release = target.removeprefix('ubuntu')
    legacy = target in ('ubuntu12.04', 'ubuntu14.04')
    files = {f'usr/lib/diagnosis/{name}': (data, 0o755) for name, data in binaries.items()}
    examples = [Path('examples/clients', name) for name in (
        'AGENTS.md', 'check.py', 'claude.json', 'codex.toml', 'cursor.json', 'vscode.json')]
    for doc in [Path('README.md'), *Path('docs').glob('*.md'), *examples]:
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
                files[('usr/' if target in ('ubuntu24.04', 'ubuntu26.04', 'debian13', 'el8', 'el9', 'el10') else '')+'lib/systemd/system/'+p.name] = (unit(target, p),0o644)
        files['usr/share/doc/agent-diagnostic/devices.conf.example'] = (Path('deploy/systemd/devices.conf.example').read_bytes().replace(b'/usr/local/bin/', b'/usr/lib/diagnosis/'),0o644)
    files['usr/lib/diagnosis/admin'] = (admin.encode(),0o755)
    manifest = ''.join(f'{hashlib.sha256(data).hexdigest()}  /{name}\n' for name,(data,_) in sorted(files.items()) if not name.startswith("usr/share/doc/"))
    files['usr/lib/diagnosis/manifest.sha256'] = (manifest.encode(),0o644)
    return files
