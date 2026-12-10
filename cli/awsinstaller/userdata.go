package awsinstaller

import "fmt"

func renderEC2UserData(defaultHostImage string) string {
	return fmt.Sprintf(`#!/bin/bash
set -euo pipefail

dnf install -y docker
systemctl enable --now docker

DATA_DEV=""
for _ in $(seq 1 30); do
  for cand in /dev/xvdf /dev/sdf; do
    if [ -b "$cand" ]; then
      DATA_DEV="$(readlink -f "$cand" || printf '%%s' "$cand")"
      break
    fi
  done
  if [ -z "$DATA_DEV" ]; then
    ROOT_SRC="$(findmnt -n -o SOURCE / || true)"
    ROOT_DISK=""
    if [ -n "$ROOT_SRC" ]; then
      ROOT_DISK="$(lsblk -no PKNAME "$ROOT_SRC" 2>/dev/null | head -n1 || true)"
      if [ -z "$ROOT_DISK" ]; then
        ROOT_DISK="$(basename "$ROOT_SRC")"
      fi
    fi
    for dev in $(lsblk -dn -o NAME,TYPE | awk '$2=="disk"{print $1}'); do
      if [ "$dev" != "$ROOT_DISK" ]; then
        DATA_DEV="/dev/${dev}"
        break
      fi
    done
  fi
  if [ -n "$DATA_DEV" ] && [ -b "$DATA_DEV" ]; then
    break
  fi
  sleep 2
done

if [ -z "$DATA_DEV" ] || [ ! -b "$DATA_DEV" ]; then
  echo "Failed to locate Host State EBS volume" >&2
  exit 1
fi

if ! blkid "$DATA_DEV" >/dev/null 2>&1; then
  mkfs.ext4 -F "$DATA_DEV"
fi

UUID="$(blkid -s UUID -o value "$DATA_DEV")"
mkdir -p /data
if ! grep -qsF "UUID=${UUID} " /etc/fstab; then
  printf 'UUID=%%s /data ext4 defaults,nofail 0 2\n' "$UUID" >> /etc/fstab
fi
if ! mountpoint -q /data; then
  mount /data
fi

mkdir -p /etc/orca-host /data/home/.config/orca-host
printf '%%s\n' %q > /etc/orca-host/default-image

cat <<'EOF' > /usr/local/bin/orca-host-run.sh
#!/bin/bash
set -euo pipefail

if ! mountpoint -q /data; then
  mount /data
fi

DEFAULT_IMAGE="$(cat /etc/orca-host/default-image)"
IMAGE="$DEFAULT_IMAGE"
if [ -s /data/home/.config/orca-host/image ]; then
  IMAGE="$(tr -d '[:space:]' < /data/home/.config/orca-host/image)"
fi

if [ "$IMAGE" = "orca-host:local" ] || [ -f /data/home/.config/orca-host/Dockerfile.toolchain ]; then
  if ! docker image inspect orca-host:local >/dev/null 2>&1; then
    if [ -f /data/home/.config/orca-host/Dockerfile.toolchain ]; then
      docker build -t orca-host:local -f /data/home/.config/orca-host/Dockerfile.toolchain /data/home/.config/orca-host
      IMAGE="orca-host:local"
    else
      IMAGE="$DEFAULT_IMAGE"
    fi
  fi
fi

if [ "$IMAGE" != "orca-host:local" ] && ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  docker pull "$IMAGE"
fi

docker rm -f orca-host >/dev/null 2>&1 || true
exec docker run --rm --name orca-host \
  -v /data:/data \
  -e HOME=/data/home \
  -e XDG_CONFIG_HOME=/data/home/.config \
  -e TMPDIR=/tmp \
  "$IMAGE"
EOF
chmod 0755 /usr/local/bin/orca-host-run.sh

cat <<'EOF' > /etc/systemd/system/orca-host.service
[Unit]
Description=Hosted Orca Host Container
After=network-online.target docker.service
Requires=docker.service

[Service]
Type=simple
ExecStart=/usr/local/bin/orca-host-run.sh
Restart=on-failure
RestartSec=5
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now orca-host.service
`, defaultHostImage)
}
