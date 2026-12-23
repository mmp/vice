#!/bin/bash
# Builds wxscrape and swimscrape and keeps both running on the scraper machine.
# Run it in screen from any directory. Ctrl-C stops both, and gives swimscrape
# time to save the messages that it holds in memory.
#
# VICE_GCS_CREDENTIALS and the SWIM_* variables that swimscrape describes must
# be set. Output goes to the terminal and to ~/scrape-logs. Each program has a current log and one
# old one of about 50 MB at most, so the logs never use more than about 200 MB.

LOG_DIR=$HOME/scrape-logs
MAX_LOG_BYTES=50000000
RESTART_DELAY=30 # seconds
# An e2-small can use half a core all the time; more is for short bursts only.
# Change this with the machine type. An e2-medium can use 1.0.
CPU_LIMIT=0.5

cd "$(dirname "$0")/../.." || exit 1

if [ -z "$VICE_GCS_CREDENTIALS" ]; then
    echo "VICE_GCS_CREDENTIALS is not set" >&2
    exit 1
fi
if ! env | grep -q '^SWIM_[A-Z]*_QUEUE='; then
    echo "No SWIM_<feed>_QUEUE variable is set" >&2
    exit 1
fi

for name in wxscrape swimscrape; do
    echo "Building $name"
    go build -o "$name" "./cmd/$name" || exit 1
done
mkdir -p "$LOG_DIR" && touch "$LOG_DIR"/{wxscrape,swimscrape}.log || exit 1

# wait_for PID: waits until the process ends, and returns its exit status. A
# trapped signal ends the wait builtin early, so it can take several tries.
wait_for() {
    local status
    wait "$1"
    status=$?
    while kill -0 "$1" 2>/dev/null; do
        wait "$1"
        status=$?
    done
    return $status
}

# supervise NAME COMMAND...: runs the command until SIGTERM, and restarts it
# whenever it exits.
supervise() {
    local log=$LOG_DIR/$1.log pid= status stopping=
    shift
    trap 'stopping=1; [ -n "$pid" ] && kill "$pid" 2>/dev/null' TERM
    while [ -z "$stopping" ]; do
        echo "=== $(date) starting: $*" >> "$log"
        "$@" >> "$log" 2>&1 &
        pid=$!
        [ -n "$stopping" ] && kill "$pid" 2>/dev/null
        wait_for "$pid"
        status=$?
        echo "=== $(date) exited with status $status" >> "$log"
        if [ -z "$stopping" ]; then
            sleep "$RESTART_DELAY" &
            pid=$!
            wait "$pid"
        fi
    done
}

# The programs append to their logs, so a log can be emptied while in use.
rotate_logs() {
    local log
    for log in "$LOG_DIR"/*.log; do
        if [ "$(wc -c < "$log")" -gt "$MAX_LOG_BYTES" ]; then
            cp "$log" "$log.1" && : > "$log"
        fi
    done
}

tail -q -n 0 -F "$LOG_DIR"/{wxscrape,swimscrape}.log &
tail=$!

supervise wxscrape ./wxscrape &
wx=$!
# Above the limit, Go collects garbage more often rather than using more memory.
# The limit does not cover the memory that the Solace library uses.
supervise swimscrape env GOMEMLIMIT=900MiB ./swimscrape -cpulimit "$CPU_LIMIT" &
swim=$!

stopping=
trap 'stopping=1; kill "$wx" "$swim" 2>/dev/null' INT TERM HUP
echo "Running. Logs are in $LOG_DIR. Press Ctrl-C to stop."
while [ -z "$stopping" ]; do
    rotate_logs
    sleep 60 &
    wait $!
done

echo "Stopping; this can take a minute"
wait_for "$wx"
wait_for "$swim"
kill "$tail"
echo "Stopped"
