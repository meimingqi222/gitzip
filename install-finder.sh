#!/bin/zsh
# Build gitzip, install it to ~/.local/bin, and register the Finder
# Quick Action (right-click a folder -> Quick Actions -> Gitzip 压缩).
set -euo pipefail

cd "${0:A:h}"

BIN_DEST="$HOME/.local/bin/gitzip"
mkdir -p "$HOME/.local/bin" "$HOME/Library/Services"

go build -o "$BIN_DEST" .
chmod +x "$BIN_DEST"
echo "installed binary: $BIN_DEST"

# Make the CLI callable by name when possible.
if [[ ":$PATH:" != *":$HOME/.local/bin:"* ]]; then
	if [[ -w /opt/homebrew/bin ]]; then
		ln -sf "$BIN_DEST" /opt/homebrew/bin/gitzip
		echo "linked: /opt/homebrew/bin/gitzip"
	else
		echo "note: ~/.local/bin is not in PATH; add it or run $BIN_DEST <folder>"
	fi
fi

WF_DEST="$HOME/Library/Services/Gitzip.workflow"
rm -rf "$WF_DEST"
cp -R "finder/Gitzip.workflow" "$WF_DEST"
BIN_DEST="$BIN_DEST" /usr/bin/perl -i -pe 's#__GITZIP_BIN__#$ENV{BIN_DEST}#g' "$WF_DEST/Contents/document.wflow"
echo "installed Finder Quick Action: $WF_DEST"

# Refresh the Services registry so Finder picks the action up.
if [[ -x /System/Library/CoreServices/pbs ]]; then
	/System/Library/CoreServices/pbs -flush 2>/dev/null || true
fi
killall pbs 2>/dev/null || true

echo "Done. In Finder, right-click a folder -> Quick Actions -> Gitzip 压缩."
echo "If the item does not appear, restart Finder with: killall Finder"
