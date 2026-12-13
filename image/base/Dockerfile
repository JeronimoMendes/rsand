# The Base Image: every Sandbox derives from it. Runs under Sysbox with its own dockerd.
FROM ubuntu:24.04
ARG DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git iptables iproute2 procps sudo less ncurses-term kitty-terminfo tini \
 && install -m0755 -d /etc/apt/keyrings \
 && curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc \
 && echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu noble stable" \
      > /etc/apt/sources.list.d/docker.list \
 && apt-get update && apt-get install -y --no-install-recommends \
      docker-ce docker-ce-cli containerd.io docker-compose-plugin docker-buildx-plugin \
 && rm -rf /var/lib/apt/lists/*
COPY ghostty.terminfo /usr/share/doc/rsand/ghostty.terminfo
RUN tic -x -o /usr/share/terminfo /usr/share/doc/rsand/ghostty.terminfo \
 && userdel -r ubuntu \
 && useradd -m -u 1000 -s /bin/bash -G docker rsand \
 && echo 'rsand ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/rsand \
 && chmod 0440 /etc/sudoers.d/rsand
COPY daemon.json /etc/docker/daemon.json
ENTRYPOINT ["/usr/bin/tini", "--"]
CMD ["sleep", "infinity"]
