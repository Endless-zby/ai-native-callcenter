-- SPDX-License-Identifier: Apache-2.0
--
-- Upgrade-alert prompt selection. This switch deliberately has no database
-- connection: it must answer calls while PostgreSQL is being upgraded or is
-- down. The prompt directory is a read-only host mount.
--
-- The exact called number wins; otherwise default.wav; otherwise the stock
-- prompt in the image. Nothing here reads luacc or AICC.

local session = session
if session == nil then return end

local PROMPTS = "/usr/local/freeswitch/sounds/aicc-prompts"
local STOCK = "/usr/local/freeswitch/sounds/en/us/callie/ivr/ivr-thank_you_for_calling.wav"
local did = session:getVariable("destination_number") or ""

local function exists(path)
  local file = io.open(path, "rb")
  if file == nil then return false end
  file:close()
  return true
end

local path = nil
if did:match("^%d+$") then
  local exact = PROMPTS .. "/" .. did .. ".wav"
  if exists(exact) then path = exact end
end
if path == nil then
  local fallback = PROMPTS .. "/default.wav"
  if exists(fallback) then path = fallback end
end
if path == nil and exists(STOCK) then path = STOCK end

session:answer()
session:execute("sleep", "300")
if path ~= nil then
  session:execute("playback", path)
end
session:hangup("NORMAL_CLEARING")
