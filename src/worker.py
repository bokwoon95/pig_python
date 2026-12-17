"""Trusted persistent main-thread Python. Control socket is separate from stdio."""
import builtins
import io
import json
import os
import socket
import sys
import traceback


def pig_type(locator, text, *, delay_ms=35):
    if not isinstance(text, str):
        raise TypeError("text must be a string")
    if "\n" in text or "\r" in text:
        raise ValueError("pig_type accepts one line; use explicit editor-appropriate line breaks")
    if type(delay_ms) is not int or delay_ms < 1:
        raise ValueError("delay_ms must be a positive integer")
    locator.press_sequentially(text, delay=delay_ms)


def main():
    sys.stdout.reconfigure(newline='\n')
    sys.stderr.reconfigure(newline='\n')
    connection = socket.create_connection(("127.0.0.1", int(sys.argv[1])))
    transport = connection.makefile("rwb", buffering=0)
    reader = io.BufferedReader(transport)
    namespace = {"__name__": "__main__", "__builtins__": builtins, "pig_type": pig_type}
    transport.write((json.dumps({"event": "ready", "token": sys.argv[2]}) + "\n").encode())
    try:
        while True:
            try:
                line = reader.readline()
            except KeyboardInterrupt:
                continue
            if not line:
                break
            request = json.loads(line)
            exception = None
            try:
                # Direct fd redirection captures native libraries/child output too.
                # Completion is published after flush; no controller pipe-drain race.
                sys.stdout.flush()
                sys.stderr.flush()
                for fd, key in ((1, "stdoutFile"), (2, "stderrFile")):
                    with open(request[key], "ab", buffering=0) as stream:
                        os.dup2(stream.fileno(), fd)
                exec(compile(request["source"], "<agent-" + request["executionID"] + ">", "exec"), namespace, namespace)
            except BaseException as error:
                exception = {"type": type(error).__name__, "message": str(error), "traceback": traceback.format_exc()}
            finally:
                sys.stdout.flush()
                sys.stderr.flush()
            transport.write((json.dumps({"event": "done", "executionID": request["executionID"], "exception": exception}) + "\n").encode())
    finally:
        reader.close()
        connection.close()


if __name__ == "__main__":
    main()
