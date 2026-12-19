FROM alpine:3.21

RUN apk add --no-cache openssh-server curl \
 && for u in alice bob deploy; do \
      adduser -D -s /bin/sh "$u" && echo "$u:*" | chpasswd -e; \
    done \
 && mkdir -p /etc/ssh/principals \
 && echo alice > /etc/ssh/principals/alice \
 && echo bob   > /etc/ssh/principals/bob \
 && echo ops   > /etc/ssh/principals/deploy

COPY sshd_config /etc/ssh/sshd_config
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

EXPOSE 22
ENTRYPOINT ["/entrypoint.sh"]
