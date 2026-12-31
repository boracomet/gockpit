# A server with systemd inside a container, to try the whole panel. Only for tests: it runs with --privileged.
ARG BASE=debian:12
FROM ${BASE}
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends systemd systemd-sysv dbus ca-certificates curl gnupg procps iproute2 openssh-server sudo bind9-dnsutils >/dev/null && apt-get clean && rm -f /lib/systemd/system/multi-user.target.wants/* /etc/systemd/system/*.wants/getty* ; systemctl mask systemd-resolved systemd-networkd systemd-timesyncd getty.target console-getty.service >/dev/null 2>&1; true
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
