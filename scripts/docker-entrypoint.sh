#!/bin/sh
# Image entrypoint. A bind-mounted /data is usually owned by root, so as root: chown /data itself
# (not its contents: that would walk thousands of files at every start), then drop to the vectr
# user and run vectr with the arguments unchanged.
set -e
if [ "$(id -u)" = 0 ]; then
	mkdir -p /data
	chown vectr:vectr /data
	exec su-exec vectr vectr "$@"
fi
exec vectr "$@"
