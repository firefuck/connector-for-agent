#!/usr/bin/env python3
"""Terminal menu (CLI mode) end to end on an isolated Xvfb display: capture,
computer use into a real Tk window, and takeover on physical input.

Physical input is a FIFO standing in for /dev/input/event0 (same struct
input_event bytes); real keyboards, GNOME Wayland and Windows are not tested.
Requires Xvfb, xdotool, xclip, ImageMagick import and Python tkinter.
Run: python3 integration/test_terminal_computer_use.py [path/to/relaydesk]
"""
import json
import os
from pathlib import Path
import pty
import secrets
import select
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request

ROOT=Path(__file__).resolve().parents[1]
BINARY=Path(sys.argv[1]) if len(sys.argv)>1 else ROOT/'dist/relaydesk-linux-amd64'
TK=r'''
import json,sys,tkinter as tk
state={'clicks':[],'text':'','ctrl_l':0}
def save():open(sys.argv[1],'w').write(json.dumps(state))
r=tk.Tk();r.geometry('900x650+0+0');r.overrideredirect(True)
e=tk.Entry(r,font=('TkDefaultFont',20));e.place(x=100,y=100,width=600,height=60)
def click(ev):state['clicks'].append([ev.x_root,ev.y_root]);save()
def key(ev):state['text']=e.get();save()
def ctrl_l(ev):state['ctrl_l']+=1;save();return 'break'
r.bind_all('<Button-1>',click,add=True);e.bind('<KeyRelease>',key);r.bind_all('<Control-l>',ctrl_l)
e.focus_force();save();r.mainloop()
'''

def wait(check,label,seconds=10):
    until=time.monotonic()+seconds
    while time.monotonic()<until:
        result=check()
        if result:return result
        time.sleep(.1)
    raise AssertionError('Timeout: '+label)

def main():
    children=[]
    with tempfile.TemporaryDirectory(prefix='rd-cli-') as directory:
        tmp=Path(directory)
        log=(tmp/'process.log').open('wb')
        try:
            port=socket.create_server(('127.0.0.1',0));address=port.getsockname();port.close()
            base='http://%s:%d'%address
            admin=secrets.token_hex(32)
            env=dict(os.environ,RELAYDESK_ADMIN_TOKEN=admin,XDG_CACHE_HOME=str(tmp/'cache'),XDG_CONFIG_HOME=str(tmp/'config'))
            with (tmp/'display').open('wb') as display:
                children.append(subprocess.Popen(['Xvfb','-displayfd',str(display.fileno()),'-screen','0','900x650x24','-nolisten','tcp'],pass_fds=(display.fileno(),),stdout=log,stderr=log))
            env.update(DISPLAY=':'+wait(lambda:(tmp/'display').read_text().strip(),'Xvfb'),XDG_SESSION_TYPE='x11')
            state_file=tmp/'tk.json'
            children.append(subprocess.Popen([sys.executable,'-c',TK,str(state_file)],env=env,stdout=log,stderr=log))
            wait(state_file.exists,'Tk window')
            def tk_state():return json.loads(state_file.read_text())
            def post(path,data,token=admin):
                request=urllib.request.Request(base+path,data=json.dumps(data).encode(),headers={'Content-Type':'application/json','Authorization':'Bearer '+token,'Accept':'application/json, text/event-stream'})
                with urllib.request.urlopen(request,timeout=15) as response:return json.load(response)
            children.append(subprocess.Popen([str(BINARY),'gateway','--listen','%s:%d'%address,'--state',str(tmp/'state.json')],env=env,stdout=log,stderr=log))
            def alive():
                try:return post('/admin/list',{})
                except (OSError,ValueError):return None
            wait(alive,'gateway')
            code=post('/admin/pair',{'name':'CLI test'})['code']
            paired=post('/pair',{'code':code},'')
            config=tmp/'connector.json';config.write_text(json.dumps(dict(gateway=base,token=paired['token'],id=paired['id'],wireguard_http=False)));config.chmod(0o600)
            agent=post('/admin/agent',{'name':'Test agent','devices':[paired['id']],'tools':['*']})['token']
            device=paired['id']
            calls=[0]
            def tool(name,**args):
                calls[0]+=1
                result=post('/mcp',{'jsonrpc':'2.0','id':calls[0],'method':'tools/call','params':{'name':name,'arguments':dict(device_id=device,**args)}},agent)['result']
                return result
            def ok(result,what):
                assert not result.get('isError'),(what,result)
                return result
            # Fake physical keyboard/mouse.
            inputs=tmp/'input';inputs.mkdir();fifo=inputs/'event0';os.mkfifo(fifo,0o600)
            holder=os.open(fifo,os.O_RDWR)
            env['RELAYDESK_INPUT_DIR']=str(inputs)
            pid,terminal=pty.fork()
            if pid==0:
                os.execve(str(BINARY),[str(BINARY),'connector','--terminal','--config',str(config)],env)
            output=bytearray()
            def read(seconds=.3):
                until=time.monotonic()+seconds
                while time.monotonic()<until:
                    ready,_,_=select.select([terminal],[],[],.05)
                    if ready:
                        try:output.extend(os.read(terminal,65536))
                        except OSError:return
            def screen():read(.1);return output.decode(errors='replace')
            def typed(line):os.write(terminal,line.encode()+b'\n')
            try:
                wait(lambda:'Started PAUSED' in screen(),'terminal menu')
                assert 'Takeover: on (evdev)' in screen(),screen()
                assert tool('session_acquire').get('isError'),'agent acquired before r'

                typed('r')
                wait(lambda:not tool('session_acquire').get('isError'),'resume')
                # Capture.
                shot=ok(tool('desktop_screenshot'),'screenshot')
                image=[c for c in shot['content'] if c['type']=='image'][0]
                meta=json.loads([c for c in shot['content'] if c['type']=='text'][0]['text'])
                assert image['mimeType']=='image/png' and (meta['width'],meta['height'])==(900,650) and meta['frame_id'],meta
                # Computer use into the Tk window.
                ok(tool('desktop_click',x=300,y=130,frame_id=meta['frame_id']),'click')
                wait(lambda:[300,130] in tk_state()['clicks'],'click received')
                assert tool('desktop_click',x=310,y=130).get('isError'),'input without a fresh screenshot accepted'
                meta=json.loads([c for c in ok(tool('desktop_screenshot'),'screenshot')['content'] if c['type']=='text'][0]['text'])
                ok(tool('desktop_type',text='RelayDesk CLI café',frame_id=meta['frame_id']),'type')
                wait(lambda:tk_state()['text']=='RelayDesk CLI café','typed text')
                meta=json.loads([c for c in ok(tool('desktop_screenshot'),'screenshot')['content'] if c['type']=='text'][0]['text'])
                ok(tool('desktop_key',key='ctrl+l',frame_id=meta['frame_id']),'key')
                wait(lambda:tk_state()['ctrl_l']==1,'shortcut')
                ok(tool('system_info'),'agent still working after its own input')
                assert 'paused (takeover)' not in screen(),'agent input caused takeover'

                # Takeover: one physical key press pauses within a second.
                time.sleep(2.1)  # past the post-Resume grace period
                os.write(holder,struct.pack('llHHi',0,0,1,30,1))
                wait(lambda:'paused (takeover)' in screen(),'takeover notice',3)
                assert tool('system_info').get('isError'),'agent kept working after physical input'
                assert tool('session_acquire').get('isError'),'agent re-acquired without a local Resume'

                typed('r')
                wait(lambda:not tool('session_acquire').get('isError'),'resume after takeover')
                ok(tool('desktop_screenshot'),'screenshot after resume')
                typed('q')
                wait(lambda:os.waitpid(pid,os.WNOHANG)[0]==pid,'connector exit')
            except BaseException:
                print(screen()[-3000:],file=sys.stderr);raise
            finally:
                try:os.kill(pid,9)
                except OSError:pass
                os.close(holder)
            print('PASS CLI mode on Xvfb: screenshot, click/type/shortcut into a real Tk window, frame guard, takeover on a physical key (FIFO evdev), resume.')
            print('Not tested: real keyboard/mouse, GNOME Wayland, Windows.')
        finally:
            for p in children:p.kill()
            log.close()

if __name__=='__main__':main()
