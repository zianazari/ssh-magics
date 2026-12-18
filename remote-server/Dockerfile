FROM alpine:3.21

RUN apk add --no-cache openssh \
 && ssh-keygen -A \
 && adduser -D -s /bin/sh user \
 && echo 'user:password' | chpasswd

EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
