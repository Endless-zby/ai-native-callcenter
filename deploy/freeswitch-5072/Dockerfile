# Derived switch image: internal SIP port 5072 instead of 5060.
#
# The edge router at the public IP runs a SIP ALG on 5060 that rewrites the
# SIP payload (220.197.177.220 -> 10.1.91.56) and the SDP media port (a
# controlled probe sent m=audio 5098 and arrived as m=audio 5100), breaking
# RTP in both directions. FreeSWITCH listens on 5072 and the edge maps
# 5072/udp to 10.1.91.56:5072, where the ALG does not look.
#
# A bind-mounted vars.xml does not work: the entrypoint rewrites vars.xml with
# sed -i, which fails on a single-file mount ("Device or resource busy").
# Changing the file at build time keeps the entrypoint's in-place rewrite.
#
# Build: docker build -f deploy/freeswitch-5072/Dockerfile -t aicc-freeswitch:5072 freeswitch
# Use:   deploy/.env  AICC_FS_IMAGE=aicc-freeswitch:5072
#
# The dialplan files are layered over the image's own copies, so the public
# 6xxx queue entry and the 6xxx/7xxx queue range in the aicc context are part
# of the switch image instead of a container-local edit that a recreate loses.
#
# On a switch image upgrade, bump FROM and rebuild; otherwise the port reverts
# to 5060 and public media breaks again.
ARG FS_BASE_IMAGE=rasonyang/freeswitch-aicc:v0.9.1
FROM ${FS_BASE_IMAGE}
USER root
RUN sed -i 's/internal_sip_port=5060/internal_sip_port=5072/' /usr/local/freeswitch/conf/vars.xml
COPY --chown=freeswitch:freeswitch conf/dialplan/public/05_aicc.xml /usr/local/freeswitch/conf/dialplan/public/05_aicc.xml
COPY --chown=freeswitch:freeswitch conf/dialplan/aicc.xml /usr/local/freeswitch/conf/dialplan/aicc.xml

# External-profile NAT handling. The base image leaves aggressive NAT
# detection off; the hotel SBC needs it on so a BYE reaches the caller's
# advertised contact. Overlay the profile here; the build context is the
# `freeswitch` directory.
COPY --chown=freeswitch:freeswitch conf/sip_profiles/external.xml /usr/local/freeswitch/conf/sip_profiles/external.xml

# PBX room-number ANI fix (scripts/aicc_inbound.lua and aicc_queue.lua). The
# base image still has the older behavior until it is rebuilt, so overlay the
# two Lua files here; the build context is the `freeswitch` directory.
COPY --chown=freeswitch:freeswitch scripts/aicc_inbound.lua /usr/local/freeswitch/scripts/aicc_inbound.lua
COPY --chown=freeswitch:freeswitch scripts/aicc_queue.lua /usr/local/freeswitch/scripts/aicc_queue.lua
