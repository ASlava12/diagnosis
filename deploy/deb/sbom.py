"""Produce a deterministic CycloneDX inventory of the shipped Go binaries."""
import hashlib
import json
import subprocess


def write_sbom(path, binaries, version):
    components = {}
    edges = []
    for binary in sorted(binaries):
        info = subprocess.check_output(['go', 'version', '-m', binary], text=True).splitlines()
        components[binary.name] = {
            'type': 'application', 'name': binary.name, 'version': version,
            'hashes': [{'alg': 'SHA-256', 'content': hashlib.sha256(binary.read_bytes()).hexdigest()}],
        }
        deps = [('stdlib', info[0].split()[-1].removeprefix('go'))]
        for line in info[1:]:
            fields = line.strip().split('\t')
            if fields[0] == 'dep':
                deps.append((fields[1], fields[2]))
            if fields[0] == '=>':
                raise ValueError('module replacement requires SBOM review')
        refs = []
        for module, ver in sorted(deps):
            ref = f'pkg:golang/{module}@{ver}'
            components[ref] = {'type': 'library', 'name': module, 'version': ver, 'purl': ref}
            refs.append(ref)
        edges.append({'ref': binary.name, 'dependsOn': refs})
    doc = {'bomFormat': 'CycloneDX', 'specVersion': '1.5', 'version': 1,
           'components': [{'bom-ref': key, **components[key]} for key in sorted(components)],
           'dependencies': edges}
    path.write_text(json.dumps(doc, sort_keys=True, indent=2) + '\n')
