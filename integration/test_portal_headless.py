#!/usr/bin/python3
"""Headless portal helper (terminal menu on GNOME Wayland) with a fake
portal: Resume only from Go in --portal mode, consent racing a Pause is
dropped, and the remembered approval is saved privately. No GNOME here."""
import importlib.util
import os
import pathlib
import stat
import tempfile
import threading
import time
import unittest

os.environ['XDG_SESSION_TYPE']='wayland'
path=pathlib.Path(__file__).resolve().parents[1]/'internal/connector/native/linux.py'
spec=importlib.util.spec_from_file_location('relaydesk_native',path)
helper=importlib.util.module_from_spec(spec);spec.loader.exec_module(helper)
from gi.repository import GLib

class FakePortal:
    gate=None
    def __init__(self,lost):self.cancel=threading.Event();self.starts=[]
    def start(self,wanted,remember):
        self.starts.append(remember)
        if FakePortal.gate:FakePortal.gate.wait(5)
        if not wanted():raise RuntimeError('Sharing request cancelled or timed out')
    def close(self):pass
    def execute(self,action,args,cancelled):return {'action':action}

class HeadlessTest(unittest.TestCase):
    def setUp(self):
        self.events=[];helper.emit=lambda **d:self.events.append(d)
        helper.Portal=FakePortal;FakePortal.gate=None
        self.loop=GLib.MainLoop()
        self.c=helper.Controller();self.c.show=lambda t:None;self.c.quit=self.loop.quit;self.c.status=lambda d:False
    def spin(self,until,timeout=3):
        end=time.monotonic()+timeout
        ctx=GLib.MainContext.default()
        while time.monotonic()<end and not until():ctx.iteration(False);time.sleep(.01)
        while ctx.pending():ctx.iteration(False)
    def kinds(self):return [e.get('event') for e in self.events]
    def test_window_ignores_resume_from_pipe(self):
        self.c.handle({'op':'resume'});self.spin(lambda:False,.3)
        self.assertTrue(self.c.paused);self.assertIsNone(self.c.portal)
    def test_resume_waits_for_consent_and_remembers_choice(self):
        self.c.remote_resume=True
        self.c.handle({'op':'resume','remember':True});self.spin(lambda:'resume' in self.kinds())
        self.assertEqual(self.c.portal.starts,[True]);self.assertFalse(self.c.paused)
        self.c.handle({'op':'execute','id':'1','action':'desktop_screenshot'})
        self.c.worker_thread=threading.Thread(target=self.c.worker,daemon=True);self.c.worker_thread.start()
        self.spin(lambda:any(e.get('id')=='1' for e in self.events))
        self.assertIn({'id':'1','data':{'action':'desktop_screenshot'}},self.events)
        self.events.clear();self.c.handle({'op':'pause'});self.spin(lambda:self.c.paused)
        self.assertTrue(self.c.paused);self.assertNotIn('pause',self.kinds()) # quiet: Go paused already
    def test_pause_during_consent_drops_it(self):
        self.c.remote_resume=True;FakePortal.gate=threading.Event()
        self.c.handle({'op':'resume'});self.spin(lambda:self.c.busy)
        self.c.handle({'op':'pause'});self.spin(lambda:self.c.generation>0)
        FakePortal.gate.set();self.spin(lambda:not self.c.busy)
        self.assertTrue(self.c.paused);self.assertNotIn('resume',self.kinds())

class TokenTest(unittest.TestCase):
    def test_token_file_private(self):
        with tempfile.TemporaryDirectory() as d:
            helper.TOKEN_FILE=os.path.join(d,'connector.json.portal-token')
            self.assertEqual(helper.load_token(),'')
            helper.save_token('abc');self.assertEqual(helper.load_token(),'abc')
            self.assertEqual(stat.S_IMODE(os.stat(helper.TOKEN_FILE).st_mode),0o600)

if __name__=='__main__':unittest.main()
