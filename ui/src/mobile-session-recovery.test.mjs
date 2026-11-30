import test from "node:test";
import assert from "node:assert/strict";
import { recoverPendingMessage } from "./mobile-cli/session-recovery.mjs";

test("reconnection may read paused history but cannot resend a pending message", async () => {
  const pending = {request_id:"original",text:"hello"};
  let reads = 0;
  const confirmed = await recoverPendingMessage({
    signal:new AbortController().signal, pending:() => pending, progress:() => {}, wait:async () => {},
    read:async () => { reads++; return {paused:true,turns:[]}; },
    send:async () => assert.fail("resent while paused"),
  });
  assert.ok(reads > 0);
  assert.equal(confirmed,false);
});

test("a lost send receipt is resolved by reading before resending", async () => {
  let message = {request_id:"original",text:"hello"};
  let sends = 0;
  const result = await recoverPendingMessage({signal:new AbortController().signal,
    pending:() => message, progress:() => {}, wait:async () => {},
    read:async () => {message = null; return {turns:[{id:"original"}]};},
    send:async () => {sends++;},
  });
  assert.equal(result,true); assert.equal(sends,0);
});

test("a long outage recovers the original receipt without a duplicate send", async () => {
  let message = {request_id:"original",text:"hello"}, reads = 0;
  const waits = [];
  const result = await recoverPendingMessage({signal:new AbortController().signal,
    pending:() => message, progress:() => {}, wait:async ms => waits.push(ms),
    read:async () => {
      if (++reads <= 8) throw Object.assign(new Error("offline"),{status:503});
      message = null;
      return {turns:[{id:"original"}]};
    },
    send:async () => assert.fail("an acknowledged message must not be sent again"),
  });
  assert.equal(result,true); assert.equal(reads,9);
  assert.deepEqual(waits,[1000,2000,4000,8000,8000,8000,8000,8000,8000]);
});

test("a retry after an unavailable host preserves the original request", async () => {
  const original = {request_id:"original",text:"hello"};
  let message = original, calls = 0;
  const result = await recoverPendingMessage({signal:new AbortController().signal,
    pending:() => message, progress:() => {}, wait:async () => {},
    read:async () => ({can_send:true,turns:[]}),
    send:async value => {
      assert.equal(value,original); calls++;
      if (calls===1) throw Object.assign(new Error("receipt lost"),{status:503});
      message = null;
    },
  });
  assert.equal(result,true); assert.equal(calls,2);
});

test("leaving a session cancels pending recovery before another read", async () => {
  const controller = new AbortController();
  const result = await recoverPendingMessage({signal:controller.signal,
    pending:() => ({request_id:"original",text:"hello"}), progress:() => {},
    wait:async () => controller.abort(), read:async () => assert.fail("read after cancellation"), send:async () => assert.fail("send after cancellation"),
  });
  assert.equal(result,false);
});


test("an explicit send-now with a file retries the same item during a running turn", async () => {
  const original = {request_id:"admission",text:"",send_now:true,attachments:[{id:"file",file:new File(["data"],"data.pdf")}]};
  let pending = original;
  const result = await recoverPendingMessage({signal:new AbortController().signal, pending:() => pending,
    wait:async () => {}, progress:() => {},
    read:async () => ({can_send:true, terminal_available:true,turns:[{id:"running-id",status:"running"}]}),
    send:async item => {assert.equal(item,original);pending = null;},
  });
  assert.equal(result,true);
});
