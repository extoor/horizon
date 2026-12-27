#!/bin/zsh
# Asks for the token of the Discord bot and stores it in deploy/local/.
source "${0:A:h}/lib.zsh"
ask discord-bot.token 'Вставь токен бота' '^[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{25,}$' 'токен бота Discord'
