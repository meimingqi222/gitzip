#!/bin/zsh
# Remove the Finder Quick Action and the installed binary.
set -euo pipefail

rm -rf "$HOME/Library/Services/Gitzip.workflow"
rm -f "$HOME/.local/bin/gitzip" /opt/homebrew/bin/gitzip

if [[ -x /System/Library/CoreServices/pbs ]]; then
	/System/Library/CoreServices/pbs -flush 2>/dev/null || true
fi
killall pbs 2>/dev/null || true

echo "Removed Gitzip Finder Quick Action and binary."
echo "If the menu item lingers, restart Finder with: killall Finder"
