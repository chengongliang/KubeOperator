ARG LEGACY_ASSETS_IMAGE=registry.cn-qingdao.aliyuncs.com/kubeoperator/server:v3.16.4-amd64

FROM ${LEGACY_ASSETS_IMAGE} AS legacy-assets

FROM golang:1.26 AS stage-build
LABEL stage=stage-build
WORKDIR /build/ko
ARG GOPROXY=https://goproxy.cn,direct
ARG GOARCH=amd64
ARG XPACK=no

ENV GO111MODULE=on \
    GOPROXY=$GOPROXY \
    CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=$GOARCH

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN make build_server_linux GOARCH=$GOARCH && \
    cp -r "$(go list -m -f '{{.Dir}}' github.com/fairwindsops/polaris)/pkg/config/checks" /build/ko/dist/checks

RUN if [ "$XPACK" = "yes" ] ; then cd xpack && sed -i 's/ ..\/KubeOperator/ \..\/..\/ko/g' go.mod && make build_linux GOARCH=$GOARCH && cp -r dist/* ../dist/ ; fi

FROM ubuntu:20.04
ARG GOARCH=amd64
ARG KUBECTL_VERSION=v1.38.0
ARG KUBECTL_BASE_URL=https://dl.k8s.io/release

RUN DEBIAN_FRONTEND=noninteractive apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get -y install --no-install-recommends ca-certificates wget curl git iputils-ping libcap2-bin tzdata && \
    rm -rf /var/lib/apt/lists/* && \
    setcap cap_net_raw=+ep /bin/ping

COPY --from=legacy-assets /usr/local/bin/validator_linux_* /usr/local/bin/
COPY --from=legacy-assets /usr/local/bin/encrypt_linux_* /usr/local/bin/
COPY --from=legacy-assets /usr/local/bin/velero /usr/local/bin/velero
COPY --from=stage-build /build/ko/dist/checks /checks

RUN wget -qO /usr/local/bin/kubectl "${KUBECTL_BASE_URL}/${KUBECTL_VERSION}/bin/linux/${GOARCH}/kubectl" && \
    chmod +x /usr/local/bin/kubectl /usr/local/bin/velero /usr/local/bin/validator_linux_* /usr/local/bin/encrypt_linux_*

WORKDIR /

COPY --from=stage-build /usr/local/go/lib/time/zoneinfo.zip /opt/zoneinfo.zip
ENV ZONEINFO=/opt/zoneinfo.zip

COPY --from=stage-build /build/ko/dist/etc /etc/
COPY --from=stage-build /build/ko/dist/usr /usr/

EXPOSE 8080

CMD ["ko-server"]
