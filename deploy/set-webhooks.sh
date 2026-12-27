#!/bin/zsh
# Asks for the Discord webhook URLs of the two channels and stores them in deploy/local/.
source "${0:A:h}/lib.zsh"
url='^https://((ptb|canary)\.)?discord(app)?\.com/api/(v[0-9]+/)?webhooks/[0-9]+/[A-Za-z0-9_-]+$'
ask discord-critical.url 'Вставь URL вебхука канала «аварии»' "$url" 'URL вебхука Discord' discord-warning.url
ask discord-warning.url 'Вставь URL вебхука канала «предупреждения»' "$url" 'URL вебхука Discord' discord-critical.url
