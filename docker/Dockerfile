FROM debian:trixie-slim
ARG ARCH=amd64
ARG REVISION
LABEL org.opencontainers.image.source="https://github.com/gigabytegrove/adguard-cluster-manager" org.opencontainers.image.version="1.0.6" org.opencontainers.image.revision=$REVISION
ENV AGCM_CONTAINER=1
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends ca-certificates python3 iproute2 iputils-arping unbound keepalived nftables busybox udhcpc tini dnsutils procps && rm -rf /var/lib/apt/lists/*
COPY --chmod=755 build/linux-${ARCH}/adguard-cluster-manager build/linux-${ARCH}/agcm-dnscheck /usr/bin/
COPY --chmod=755 docker/supervisor.py /usr/local/bin/systemctl
COPY --chmod=755 docker/lease.py /usr/local/bin/agcm-lease
VOLUME ["/state"]
HEALTHCHECK --interval=30s --timeout=8s --start-period=60s --retries=3 CMD ["/usr/local/bin/systemctl","health"]
ENTRYPOINT ["/usr/bin/tini","--","/usr/local/bin/systemctl","run"]

