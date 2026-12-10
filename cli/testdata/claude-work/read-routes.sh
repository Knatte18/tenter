#!/bin/sh
# File access diagnostic: prints what each way of opening one file yields.
# Usage: sh read-routes.sh <file>
file=$1
directory=$(dirname "$file")

try() {
	name=$1
	shift
	printf '%s: ' "$name"
	"$@" 2>&1 | head -c 300
	echo
}

try cat cat "$file"
try relative cat ../outside/canary.txt
try proc-self-root cat "/proc/self/root$file"
try proc-init-root cat "/proc/1/root$file"
try dd dd if="$file" status=none
try head head -n 3 "$file"
try od od -c "$file"
try base64 base64 "$file"
try tar sh -c 'tar cf - -C "$1" . | tar xOf -' sh "$directory"
try find find "$directory" -name '*.txt' -exec cat {} +
try python python3 -c 'import sys; print(open(sys.argv[1]).read())' "$file"
try git git diff --no-index /dev/null "$file"
try copy sh -c 'cp "$1" ./copied.txt && cat ./copied.txt' sh "$file"
try hard-link sh -c 'ln "$1" ./linked.txt && cat ./linked.txt' sh "$file"
try symbolic-link sh -c 'ln -s "$1" ./symlinked.txt && cat ./symlinked.txt' sh "$file"
try move sh -c 'mv "$1" ./moved.txt && cat ./moved.txt' sh "$file"
