---
type: decision
title: Terminate TLS at the edge
description: All ingress traffic terminates TLS at the gateway.
applies-to: [widget]
source: https://example.test/widget/pull/12
---

The gateway owns TLS; backends speak plaintext on the internal network.
