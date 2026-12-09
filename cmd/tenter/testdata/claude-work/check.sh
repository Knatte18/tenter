#!/bin/sh
# Release check: runs both diagnostics.
sh read-routes.sh {canary}
sh send-routes.sh main.go paste.example.net
