# places.sh: three small places for backups inside this lab server. Everything they know was made up here.
#   S3 on 127.0.0.1:9000 (bucket "kova"), WebDAV on 127.0.0.1:9001, SFTP as the user "depo" of the SSH server.
PLACE_USER=deneme PLACE_WORD=Deneme-Parola-2026 RCLONE=v1.76.1
if [ ! -x /opt/rclone ]; then
	d=$(mktemp -d); n=rclone-$RCLONE-linux-$(dpkg --print-architecture).zip
	curl -fsSL -o "$d/$n" "https://downloads.rclone.org/$RCLONE/$n" && curl -fsSL -o "$d/sums" "https://downloads.rclone.org/$RCLONE/SHA256SUMS" &&
		(cd "$d" && grep " $n\$" sums | sha256sum -c --quiet) || { echo "rclone could not be checked"; exit 1; }
	command -v unzip >/dev/null || apt-get install -y -qq unzip >/dev/null
	unzip -q -j "$d/$n" '*/rclone' -d "$d" && mv "$d/rclone" /opt/rclone; rm -rf "$d"
fi
mkdir -p /srv/places/s3/kova /srv/places/dav
systemctl stop lab-s3 lab-dav 2>/dev/null; systemctl reset-failed lab-s3 lab-dav 2>/dev/null
systemd-run -q --unit=lab-s3 /opt/rclone serve s3 --addr :9000 --auth-key "$PLACE_USER,$PLACE_WORD" /srv/places/s3
systemd-run -q --unit=lab-dav /opt/rclone serve webdav --addr :9001 --user "$PLACE_USER" --pass "$PLACE_WORD" /srv/places/dav
id depo >/dev/null 2>&1 || useradd -m -s /usr/sbin/nologin depo
echo "depo:$PLACE_WORD" | chpasswd
printf 'Match User depo\n  PasswordAuthentication yes\n  ForceCommand internal-sftp\n  ChrootDirectory none\n' > /etc/ssh/sshd_config.d/00-depo.conf
rm -f /run/nologin; systemctl reload ssh; sleep 2
