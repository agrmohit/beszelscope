# The runtime base, digest-pinned since it ships in the image. One pair of ARGs
# feeds both FROM and the base labels, so the two cannot drift apart.
# distroless/static: no shell, runs as uid 65532, ships CA certificates for the hub's TLS.
ARG BASE_IMAGE=gcr.io/distroless/static-debian13:nonroot
ARG BASE_DIGEST=sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

# The image holds the release binary `make dist` built and the release
# attested, not a second build of it. This stage runs no commands, so both
# platforms build without emulation.
FROM ${BASE_IMAGE}@${BASE_DIGEST}
# ARGs are scoped to their stage, so these are declared again here.
# release.yml passes VERSION (the tag), REVISION (the commit) and CREATED (the
# commit's time). The image config's own created field is still the build time.
ARG BASE_IMAGE BASE_DIGEST
ARG TARGETARCH
ARG VERSION
ARG REVISION=
ARG CREATED=
LABEL org.opencontainers.image.title="beszelscope" \
      org.opencontainers.image.description="beszelscope: a read-only MCP server for a Beszel hub" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}" \
      org.opencontainers.image.created="${CREATED}" \
      org.opencontainers.image.source="https://github.com/agrmohit/beszelscope" \
      org.opencontainers.image.url="https://github.com/agrmohit/beszelscope" \
      org.opencontainers.image.documentation="https://github.com/agrmohit/beszelscope#readme" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.base.name="${BASE_IMAGE}" \
      org.opencontainers.image.base.digest="${BASE_DIGEST}"
COPY dist/beszelscope_${VERSION}_linux_${TARGETARCH} /beszelscope
# In a container the published port is the boundary, so listen on every interface.
ENV BESZELSCOPE_HTTP_ADDR=0.0.0.0:8080
EXPOSE 8080
ENTRYPOINT ["/beszelscope"]
CMD ["http"]
