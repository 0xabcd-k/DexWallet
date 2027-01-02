FROM alpine:3.25.1
WORKDIR /opt
COPY --chmod=0555 api beta ./
COPY beta.yaml ./
COPY business ./manifest/sql/diff/business
USER 65532:65532
