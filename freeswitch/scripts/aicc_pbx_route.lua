-- SPDX-License-Identifier: Apache-2.0
--
-- Is this a PBX-delivered room call reaching a platform number?
--
-- A PBX can register every room under one SIP account and put the room number
-- in the From display name:
--
--   From: "2110" <sip:1088@...>
--
-- FreeSWITCH sees aicc_extension=1088, caller_id_number=1088 and
-- caller_id_name=2110. The aicc_platform_number rule would otherwise mark it
-- OUTBOUND because it cannot tell it from an agent dialling a platform DID.
-- A call is a PBX-delivered inbound call when all of these hold:
--
--   aicc_extension is set and equals caller_id_number (the registered account)
--   caller_id_name is numeric and differs from caller_id_number (the room)
--   aicc_call_type is still empty (click-to-dial and other explicit types win)
--
-- Arguments are passed by the dialplan condition; the script writes true or
-- false like aicc_did_route.lua.

local name = (argv[1] or ""):gsub("^%s+", ""):gsub("%s+$", "")
local number = (argv[2] or ""):gsub("^%s+", ""):gsub("%s+$", "")
local extension = (argv[3] or ""):gsub("^%s+", ""):gsub("%s+$", "")
local call_type = (argv[4] or ""):gsub("^%s+", ""):gsub("%s+$", "")

local is_pbx = call_type == "" and
  extension ~= "" and extension == number and
  name ~= "" and name ~= number and name:match("^%d+$") ~= nil

stream:write(is_pbx and "true" or "false")
