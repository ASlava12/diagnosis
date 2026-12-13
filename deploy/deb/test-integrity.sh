#!/bin/sh
# A controlled utility fixture in a disposable, offline container.
set -eu
arch=$1
tar -C dist/release -cf - install-diagnosis.sh diagnosis-admin.sh "agent-diagnostic-linux-$arch" "diagnosis-smart-linux-$arch" |
docker run --rm --platform "linux/$arch" --network none -i ubuntu:22.04 sh -ec '
tar xf - 2>/dev/null
cat > /usr/bin/lspci <<EOF
#!/bin/sh
echo "00:00.0 0600: 8086:1234"
EOF
chmod 755 /usr/bin/lspci
sh install-diagnosis.sh --no-start
mkdir -p /run/diagnosis-status
collector=/usr/local/bin/diagnosis-smart
file=/run/diagnosis-status/status.json
"$collector" --status
grep -q get_pci_inventory "$file"
sed -i "s/1234/5678/" /usr/bin/lspci
"$collector" --status
if grep -q get_pci_inventory "$file"; then exit 1; fi
sh install-diagnosis.sh --upgrade
"$collector" --status
if grep -q get_pci_inventory "$file"; then exit 1; fi
sh diagnosis-admin.sh --pin-utilities
"$collector" --status
grep -q get_pci_inventory "$file"
chmod 777 /usr/bin/lspci
"$collector" --status
if grep -q get_pci_inventory "$file"; then exit 1; fi
/usr/local/sbin/uninstall-diagnosis
sh diagnosis-admin.sh --check-removed
'
