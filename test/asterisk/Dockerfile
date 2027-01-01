# Asterisk for the integration tests, built from the official source tarball
# with only the modules the tests need. There is no official Docker image.
#
# The versions and their sha256 are in integration_test.go.
FROM debian:bookworm-slim AS build
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential bzip2 ca-certificates curl patch pkg-config \
    libedit-dev libjansson-dev libsqlite3-dev libssl-dev libxml2-dev libxslt1-dev uuid-dev
ARG ASTERISK_VERSION
ARG ASTERISK_SHA256
WORKDIR /src
RUN curl -fsSLo asterisk.tar.gz \
      "https://downloads.asterisk.org/pub/telephony/asterisk/releases/asterisk-${ASTERISK_VERSION}.tar.gz" \
    && echo "${ASTERISK_SHA256}  asterisk.tar.gz" | sha256sum -c - \
    && tar -xzf asterisk.tar.gz --strip-components=1 \
    && rm asterisk.tar.gz
RUN ./configure --with-pjproject-bundled
RUN make menuselect.makeopts \
    && menuselect/menuselect --disable-all \
        --enable app_dial \
        --enable chan_pjsip \
        --enable pbx_config \
        --enable res_geolocation \
        --enable res_pjproject \
        --enable res_pjsip \
        --enable res_pjsip_authenticator_digest \
        --enable res_pjsip_endpoint_identifier_ip \
        --enable res_pjsip_endpoint_identifier_user \
        --enable res_pjsip_outbound_authenticator_digest \
        --enable res_pjsip_outbound_registration \
        --enable res_pjsip_pubsub \
        --enable res_pjsip_registrar \
        --enable res_pjsip_sdp_rtp \
        --enable res_pjsip_session \
        --enable res_rtp_asterisk \
        --enable res_sorcery_astdb \
        --enable res_sorcery_config \
        --enable res_sorcery_memory \
        --enable res_statsd \
        menuselect.makeopts
RUN make -j3 && make install DESTDIR=/out
# /var/run is a symlink in the final image, so COPY cannot write a directory there
RUN rm -r /out/var/run

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    libedit2 libjansson4 libsqlite3-0 libssl3 libuuid1 libxml2 libxslt1.1 \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ /
COPY etc/ /etc/asterisk/
# Empty files for the optional configs Asterisk would log as missing, so that any warning or
# error left in the log is about the config under test
RUN ldconfig && mkdir -p /run/asterisk && cd /etc/asterisk \
    && touch acl.conf ccss.conf cdr.conf cel.conf features.conf geolocation.conf \
        pjproject.conf statsd.conf udptl.conf
CMD ["asterisk", "-f", "-n"]
