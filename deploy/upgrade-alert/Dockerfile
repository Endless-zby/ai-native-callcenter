# syntax=docker/dockerfile:1
# SPDX-License-Identifier: Apache-2.0
#
# A deliberately small FreeSWITCH image used only during a switch upgrade.
# It answers every call on the same 5072/5080 ports, plays one prompt and
# hangs up. It has no PostgreSQL, ESL consumers, queues, agents or business
# dialplan; the normal switch is stopped while this one owns the ports.
#
# Build (test host already has the derived 5072 switch image):
#   docker build -f deploy/upgrade-alert/Dockerfile \
#     --build-arg FS_BASE_IMAGE=aicc-freeswitch:5072 \
#     -t aicc-freeswitch:upgrade-alert deploy/upgrade-alert
#
# For a release build the default public switch image is used.
ARG FS_BASE_IMAGE=rasonyang/freeswitch-aicc:v0.9.1
FROM ${FS_BASE_IMAGE}

USER root

# The production/test switch uses 5072 for the internal profile and 5080 for
# the carrier profile. A base image built for 5060 is corrected here.
RUN sed -i 's/internal_sip_port=5060/internal_sip_port=5072/' /usr/local/freeswitch/conf/vars.xml \
    && sed -i 's/internal_auth_calls=true/internal_auth_calls=false/' /usr/local/freeswitch/conf/vars.xml \
    && sed -i '/param name="apply-inbound-acl" value="domains"/d' /usr/local/freeswitch/conf/sip_profiles/internal.xml

# No database-backed modules: this image must start even when PostgreSQL is
# being upgraded or is unreachable.
RUN sed -i \
      -e 's|<load module="mod_pgsql"/>|<!-- upgrade-alert: no database -->|' \
      -e 's|<load module="mod_lua"/>|<!-- upgrade-alert: no business dialplan -->|' \
      -e 's|<load module="mod_callcenter"/>|<!-- upgrade-alert: no queues -->|' \
      -e 's|<load module="mod_audio_stream"/>|<!-- upgrade-alert: no audio streaming -->|' \
      /usr/local/freeswitch/conf/autoload_configs/modules.conf.xml

# Replace the business contexts. Both profiles use one of these, so every call
# on 5072 and 5080 reaches the same prompt.
COPY conf/dialplan/aicc.xml /usr/local/freeswitch/conf/dialplan/aicc.xml
COPY conf/dialplan/public.xml /usr/local/freeswitch/conf/dialplan/public.xml
COPY conf/dialplan/default.xml /usr/local/freeswitch/conf/dialplan/default.xml
COPY scripts/aicc_alert.lua /usr/local/freeswitch/scripts/aicc_alert.lua
COPY docker-entrypoint.sh /usr/local/bin/upgrade-alert-entrypoint.sh
RUN chmod 0755 /usr/local/bin/upgrade-alert-entrypoint.sh \
    && chown -R freeswitch:freeswitch /usr/local/freeswitch/conf

# The stock healthcheck expects an ESL password and a running business switch;
# the switch scripts check the SIP ports instead.
HEALTHCHECK NONE

ENTRYPOINT ["/usr/local/bin/upgrade-alert-entrypoint.sh"]
CMD ["freeswitch", "-u", "freeswitch", "-g", "freeswitch", "-nonat", "-nf"]
