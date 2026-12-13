"""One matrix for package generation and signed APT indexes."""
SUITES = {
    'ubuntu12.04': 'precise', 'ubuntu14.04': 'trusty',
    'ubuntu16.04': 'xenial', 'ubuntu18.04': 'bionic',
    'ubuntu20.04': 'focal', 'ubuntu22.04': 'jammy',
    'ubuntu24.04': 'noble', 'ubuntu26.04': 'resolute',
    'debian11': 'bullseye', 'debian12': 'bookworm', 'debian13': 'trixie',
}


def architectures(target):
    return ('amd64',) if target == 'ubuntu12.04' else ('amd64', 'arm64')


def unit(target, source):
    text = source.read_text().replace('/usr/local/bin/', '/usr/lib/diagnosis/')
    if target in ('ubuntu16.04', 'ubuntu18.04', 'ubuntu20.04', 'debian11', 'el8'):
        text = text.replace('LoadCredential=keys.txt:/etc/agent-diagnostic/keys.txt\n', '')
        text = text.replace('%d/keys.txt', '/etc/agent-diagnostic/keys.txt')
        text = text.replace('DynamicUser=yes', 'User=agent-diagnostic\nGroup=agent-diagnostic')
    if target == 'ubuntu16.04' and source.suffix == '.service':
        # systemd 229 removes RuntimeDirectory after a oneshot finishes.
        text = '\n'.join(line for line in text.splitlines()
                         if not line.startswith(('RuntimeDirectory', 'SystemCallFilter=@',
                                                 'SystemCallFilter=~@'))) + '\n'
        text = text.replace('ProtectSystem=strict', 'ProtectSystem=full\nReadOnlyDirectories=/')
        text = text.replace('InaccessiblePaths=', 'InaccessibleDirectories=')
        text = text.replace('MemoryMax=', 'MemoryLimit=')
        if source.stem != 'agent-diagnostic':
            text = text.replace('SystemCallErrorNumber=',
                                'SystemCallFilter=~mount umount2 pivot_root reboot swapon swapoff\nSystemCallErrorNumber=')
            if source.stem == 'diagnosis-status':
                text = text.replace('IPAddressDeny=any', 'PrivateNetwork=yes')
            directory = 'diagnosis' if source.stem == 'diagnosis-smart' else source.stem
            text = text.replace('[Service]', '[Service]\nReadWriteDirectories=/run/' + directory)
    return text.encode()
