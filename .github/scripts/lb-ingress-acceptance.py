"""Exercise real Nginx reloads and a held request on an ephemeral Actions runner."""
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading

sys.path.insert(0, str(Path(__file__).resolve().parents[2]/'deploy/lb-controller'))
import ingress


def main():
    if os.environ.get('GITHUB_ACTIONS') != 'true' or os.geteuid() != 0:
        raise SystemExit('Use a dedicated hosted Actions runner')
    release = threading.Event()
    servers = []
    for i, key in enumerate(('a', 'b')):
        class Backend(BaseHTTPRequestHandler):
            identity = key
            def log_message(self, *_):
                pass
            def do_GET(self):
                self.send_response(200)
                self.send_header('X-Sub2API-Instance', self.identity*32)
                self.end_headers()
                self.wfile.write((self.identity+'\n').encode())
                self.wfile.flush()
                if self.path=='/v1/stream':
                    release.wait(30)
                    self.wfile.write(b'complete\n')
        server = ThreadingHTTPServer(('127.0.0.1',19841+i), Backend)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        servers.append(server)
    pool=Path('/etc/nginx/conf.d/maintenance-acceptance.conf')
    original="""upstream demo_pool {
    server 127.0.0.1:19841 weight=4;
    server 127.0.0.1:19842 weight=1;
    keepalive 8;
}
server {
    listen 127.0.0.1:19840;
    server_name demo.example;
    location /v1/ {
        proxy_buffering off;
        proxy_pass http://demo_pool;
    }
}
"""
    def request(path):
        conn=http.client.HTTPConnection('127.0.0.1',19840,timeout=20)
        conn.request('GET',path,headers={'Host':'demo.example'})
        res=conn.getresponse()
        if res.status!=200:
            raise AssertionError(res.status)
        return conn,res
    def serving():
        conn,res=request('/v1/id')
        try:return res.read().decode().strip()
        finally:conn.close()
    try:
        pool.write_text(original)
        subprocess.run(['systemctl','restart','nginx'],check=True)
        ids={'a':'a'*32,'b':'b'*32}
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            plan=ingress.prepare('demo',root,ids,domain='demo.example')
            stream,res=request('/v1/stream')
            target=res.readline().decode().strip()
            try:
                ingress.switch(root,target,True,ids,plan['fingerprint'])
                visits={serving() for _ in range(12)}
                assert visits==set(ids)-{target},visits
                release.set()
                assert res.read()==b'complete\n'
            finally:stream.close()
            ingress.switch(root,target,False,ids,plan['fingerprint'])
            assert {serving() for _ in range(20)}==set(ids)
            assert pool.read_text()==original
            print(json.dumps({'entry':'demo.example','new_requests':12,'held_request_completed':True,'weights_restored':True}))
    finally:
        release.set()
        pool.unlink(missing_ok=True)
        for server in servers:
            server.shutdown()


if __name__=='__main__':
    main()
