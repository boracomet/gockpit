#!/bin/bash
# pair-setup.sh DOMAIN: makes this empty server a mail server for DOMAIN. Used by pair.sh.
d=$1; set -e
# The names of both servers come from their own DNS, all others from Docker.
printf 'nameserver 127.0.0.1\nnameserver 127.0.0.11\n' > /etc/resolv.conf
gockpit setup --en --email "admin@$d" --name Bora
apt-get install -y -q sqlite3 >/dev/null
for p in mail dns; do gockpit software install $p --en; done

# Pebble, the test server of Let's Encrypt
v=v2.10.3
case $(dpkg --print-architecture) in
amd64) a=amd64 sum=7e33cf3e426b67e9e647c44e8cc91683caa8ab331f7a99e5e27fcee291c4c7e2 ;;
*) a=arm64 sum=1dc8fa9b1dd68529eb62fe685d3a40d5929cea8a17fefbff0940aed0901a1a47 ;;
esac
mkdir -p /opt/pebble; cd /opt/pebble
curl -fsSL "https://github.com/letsencrypt/pebble/releases/download/$v/pebble-linux-$a.tar.gz" -o p.tgz
echo "$sum  p.tgz" | sha256sum -c - >/dev/null
tar xzf p.tgz; find . -name pebble -type f -exec install -m 755 {} /usr/local/bin/pebble \;
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=localhost -addext subjectAltName=DNS:localhost,IP:127.0.0.1 -keyout key.pem -out ca.pem 2>/dev/null
chmod 644 ./*.pem
echo '{"pebble":{"listenAddress":"127.0.0.1:14000","managementListenAddress":"127.0.0.1:15000","certificate":"/opt/pebble/ca.pem","privateKey":"/opt/pebble/key.pem","httpPort":80,"tlsPort":443,"ocspResponderURL":"","externalAccountBindingRequired":false}}' > c.json
printf '[Service]\nEnvironment=PEBBLE_VA_NOSLEEP=1 PEBBLE_WFE_NONCEREJECT=0\nExecStart=/usr/local/bin/pebble -config /opt/pebble/c.json\n' > /etc/systemd/system/pebble.service
mkdir -p /etc/systemd/system/gockpit.service.d; printf '[Service]\nEnvironment=GOCKPIT_ACME_CA=/opt/pebble/ca.pem\n' > /etc/systemd/system/gockpit.service.d/lab.conf
sqlite3 "$(find /var/lib/gockpit -name '*.db' | head -1)" "INSERT INTO settings (key, value) VALUES ('acme_directory', 'https://localhost:14000/dir') ON CONFLICT (key) DO UPDATE SET value = excluded.value"
systemctl daemon-reload; systemctl restart pebble gockpit
for _ in $(seq 40); do curl -sk -o /dev/null https://127.0.0.1:8443/ && break; sleep .25; done
gockpit dns add "$d" --en
gockpit dns set "$d" panel A "$(hostname -I | tr ' ' '\n' | grep -v : | head -1)" --en
gockpit mail add "$d" --en

# Both servers stand in a private network. Rspamd shall treat them like strangers all the same, and give points by name.
mkdir -p /etc/rspamd/override.d; echo 'local_addrs = ["127.0.0.0/8", "::1"];' > /etc/rspamd/override.d/options.inc
cat > /etc/rspamd/rspamd.local.lua <<'E'
for _, n in ipairs({4, 8, 12, 30}) do
  rspamd_config['LAB_POINTS_' .. n] = {
    callback = function(task)
      local s = task:get_subject()
      return not task:get_user() and s ~= nil and s:find('points' .. n .. '$') ~= nil
    end,
    score = n,
  }
end
E
rspamadm configtest -q && systemctl restart rspamd
