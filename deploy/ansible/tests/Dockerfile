# A Debian host with systemd and Ansible, for tests/run.sh: the role runs on it
# with a local connection, as it would on a real host.
FROM debian:13
ENV container=docker
RUN apt-get update \
 && apt-get install -y --no-install-recommends systemd systemd-sysv dbus cron \
      python3 ansible-core ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && systemctl mask getty.target systemd-logind.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
