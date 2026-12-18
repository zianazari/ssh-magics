FROM alpine:3.21
RUN apk add --no-cache openssh-client sshpass curl postgresql-client
COPY ssh_config /etc/ssh/ssh_config.d/lab.conf
CMD ["sleep", "infinity"]
