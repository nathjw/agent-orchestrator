# Checkpoint pauses

Use a cooperative pause only for explicit coordination, never as an automatic
resource scheduler. Human Stop, locks and queue cancellation remain authoritative.

```sh
ao work pause request --session LEAD --checkpoint POINT --reason REASON --request-id ID
```

The existing Chat lead receives the requested stop point. At that point the lead
runs `ao work pause ack ID`, ends its turn with a brief paused response, and waits.
It must not report done, send acknowledgement pings or poll. An ended turn alone
is not an acknowledgement. The daemon notifies the requester after both the
acknowledgement and turn completion are proven.

The requester continues with `ao work pause resume ID --message INSTRUCTIONS`,
or withdraws an unneeded request with `ao work pause cancel ID`. Inspect a known
request with `ao work pause get ID`. Reuse an ID only for an exact retry.
