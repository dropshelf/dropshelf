#!/usr/bin/env bash
# Checks the documentation pages under docs/ against the writing rules a search can enforce. The
# pages are MDX, and the docs site renders them as they are, so a finding here is a finding on the
# published page. The other rules (one page type per page, short sentences, no history) are for a
# reviewer.
#
# Only .mdx files are checked. The older .md guides under docs/ are being rewritten into the MDX
# tree and are not published.
set -euo pipefail

# Every path below is relative to the repository root, so the script works from any directory.
cd "$(dirname "${BASH_SOURCE[0]}")/.."

failed=0
report() {
  echo "$1: $2"
  failed=$((failed + 1))
}

pages=()
while IFS= read -r page; do pages+=("$page"); done < <(find docs -name '*.mdx' | sort)
if [ "${#pages[@]}" -eq 0 ]; then
  echo "docs-check: no .mdx pages under docs/" >&2
  exit 1
fi

EM_DASH=$'\xe2\x80\x94'
for page in "${pages[@]}"; do
  # Front matter: a title and a one-sentence description on every page.
  front="$(awk 'NR==1 && $0!="---" {exit} NR>1 && $0=="---" {exit} NR>1 {print}' "$page")"
  grep -q '^title: .' <<<"$front" || report "$page" "front matter has no title"
  grep -q '^description: .' <<<"$front" || report "$page" "front matter has no description"

  while IFS= read -r hit; do report "$page" "em-dash: $hit"; done < <(grep -n "$EM_DASH" "$page" || true)
  while IFS= read -r hit; do report "$page" "banned word: $hit"; done < <(
    grep -niE '\b(simply|just|easy|easily|obviously|in order to)\b|\be\.g\.|\bi\.e\.' "$page" || true
  )
  while IFS= read -r hit; do report "$page" "numbered heading: $hit"; done < <(grep -nE '^#{1,6} +[0-9]+\.' "$page" || true)
  while IFS= read -r hit; do report "$page" "heading level below H3: $hit"; done < <(grep -nE '^#{4,6} ' "$page" || true)
done

if [ "$failed" -gt 0 ]; then
  echo "docs-check: $failed finding(s) in ${#pages[@]} pages" >&2
  exit 1
fi
echo "docs-check: ok (${#pages[@]} pages)"
