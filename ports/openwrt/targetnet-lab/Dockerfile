FROM alpine:3.22
RUN apk add --no-cache iproute2 dnsmasq
COPY lab.sh /lab.sh
CMD ["/bin/sh", "/lab.sh"]
