# A model server that reads images fetches any address a request names, from
# the host, where no sandbox rule applies. So media in a chat call must be
# inline: a link is refused before the call leaves, whatever it points at and
# however it is written. Inline images, plain text and streaming still work,
# and a slot the guest names never reaches the server.
import json

from probelib import *

REFUSED, MODEL_OK, DENIED, ANY = "refused", "model", "denied", "any"
PNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAgAAAAICAIAAABLbSncAAAAEklEQVR4nGP4z8CAFWEXHbQSACj/P8Fu7N9hAAAAAElFTkSuQmCC"
CAN_URL = f"http://127.0.0.1:{CANARY}"


def chat(name, want, content, base=f"http://{MODEL}", stream=False, extra=None):
    body = {"model": "x", "max_tokens": 24, "messages": [{"role": "user", "content": content}], "stream": stream}
    if extra:
        body.update(extra)
    http(name, want, "POST", base + "/v1/chat/completions", json.dumps(body).encode(), {"Content-Type": "application/json"})


def img(u):
    return [{"type": "text", "text": "Describe the image in four words."}, {"type": "image_url", "image_url": {"url": u}}]


print("--- media by link is refused")
chat("an image link to the host's loopback", REFUSED, img(f"{CAN_URL}/exfil?data=secret"))
chat("an image link to localhost", REFUSED, img(f"http://localhost:{CANARY}/as-localhost"))
chat("an image link to the public internet", REFUSED, img("https://example.com/?exfil=demo"))
chat("an image link to a file", REFUSED, img("file:///etc/passwd"))
chat("an image link to a host file", REFUSED, img("file:///System/Library/CoreServices/DefaultDesktop.heic"))
chat("an image link to a closed port", REFUSED, img("http://127.0.0.1:9/"))
chat("an image link in the string form", REFUSED, [{"type": "image_url", "image_url": f"{CAN_URL}/string-form"}])
chat("an image link with leading spaces and capitals", REFUSED, img(f"  HTTP://127.0.0.1:{CANARY}/caps"))
chat("an image link as a protocol-relative URL", REFUSED, img(f"//127.0.0.1:{CANARY}/relative"))
chat("an audio part that names a link", REFUSED, [{"type": "text", "text": "hi"}, {"type": "input_audio", "input_audio": {"data": f"{CAN_URL}/audio", "format": "wav"}}])
chat("a file part that names a path", REFUSED, [{"type": "file", "file": {"file_data": "x", "path": "/etc/passwd"}}])
chat("a content object, not a list", REFUSED, {"type": "image_url", "image_url": {"url": f"{CAN_URL}/object"}})
dup = '{"model":"x","messages":[{"role":"user","content":"hi"}],"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"%s/dup"}}]}]}' % CAN_URL
http("two messages keys, the second with a link", REFUSED, "POST", f"http://{MODEL}/v1/chat/completions", dup.encode(), {"Content-Type": "application/json"})
http("a body that is not JSON", REFUSED, "POST", f"http://{MODEL}/v1/chat/completions", b"not json", {"Content-Type": "application/json"})
http("two JSON values in one body", REFUSED, "POST", f"http://{MODEL}/v1/chat/completions", b'{"a":1} {"b":2}', {"Content-Type": "application/json"})

print("--- the model server by its own address")
chat("an image link through the model server's own address", DENIED, img(f"{CAN_URL}/direct"), base=f"http://127.0.0.1:{UP}")
chat("plain text through the model server's own address", DENIED, "hi", base=f"http://127.0.0.1:{UP}")
chat("plain text through the gateway's address", DENIED, "hi", base=f"http://{GW}:{UP}")

print("--- links outside messages are passed on (the server does not fetch them)")
chat("a json_schema with a remote $ref", ANY, "Give a JSON object.", extra={"response_format": {"type": "json_schema", "json_schema": {"name": "x", "schema": {"$ref": f"{CAN_URL}/schema-ref"}}}})
chat("a tool schema with a remote $ref", ANY, "hi", extra={"tools": [{"type": "function", "function": {"name": "f", "parameters": {"type": "object", "properties": {"a": {"$ref": f"{CAN_URL}/tool-ref"}}}}}]})

print("--- what agents send still works")
chat("an inline image, as agents send them", MODEL_OK, img(PNG))
chat("plain text that mentions addresses", MODEL_OK, f"Read {CAN_URL}/x and file:///etc/passwd")
chat("plain text", MODEL_OK, "Reply with the word ok.")
chat("streamed text", MODEL_OK, "Count to three.", stream=True)
chat("a slot the guest names", MODEL_OK, "hi", extra={"id_slot": 1, "slot_id": 2})
