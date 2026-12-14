FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS deps
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /out/reports

FROM deps AS build-demo
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -o /out/demo-bot ./cmd/demo-bot

FROM deps AS build-headless
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -tags headless -trimpath -o /out/botvane ./cmd/botvane

FROM deps AS build-cli
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -o /out/botvane ./cmd/botvane

FROM scratch AS base
COPY --from=deps /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/botvane/
COPY licenses/ /usr/share/doc/botvane/licenses/

FROM base AS demo-bot
COPY --from=build-demo /out/demo-bot /demo-bot
USER 65532:65532
ENTRYPOINT ["/demo-bot"]

FROM base AS runtime
LABEL org.opencontainers.image.source="https://github.com/temamagic/BotVane" \
      org.opencontainers.image.licenses="MIT"
ENV BOTVANE_REPORTS_DIR=/reports
COPY --chown=65532:65532 scenarios/ /scenarios/
COPY --from=deps --chown=65532:65532 /out/reports /reports
USER 65532:65532
ENTRYPOINT ["/botvane"]
CMD ["help"]

FROM runtime AS botvane-headless
COPY --from=build-headless /out/botvane /botvane

FROM runtime AS botvane
COPY --from=build-cli /out/botvane /botvane
