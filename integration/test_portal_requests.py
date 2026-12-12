#!/usr/bin/python3
"""Run with dbus-run-session. Real Gio request/Response routing, fake portal."""
import importlib.util
from pathlib import Path
import threading
import unittest
from gi.repository import Gio, GLib

spec=importlib.util.spec_from_file_location('native',Path(__file__).resolve().parents[1]/'internal/connector/native/linux.py')
module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)

class RequestTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bus=Gio.bus_get_sync(Gio.BusType.SESSION,None)
        cls.bus.call_sync('org.freedesktop.DBus','/org/freedesktop/DBus','org.freedesktop.DBus','RequestName',GLib.Variant('(su)',(module.DEST,0)),None,Gio.DBusCallFlags.NONE,2000,None)
        cls.loop=GLib.MainLoop();cls.thread=threading.Thread(target=cls.loop.run);cls.thread.start()
    @classmethod
    def tearDownClass(cls):cls.loop.quit();cls.thread.join(timeout=3)
    def test_accept_and_deny(self):
        xml='<node><interface name="org.freedesktop.portal.RemoteDesktop"><method name="CreateSession"><arg type="a{sv}" direction="in"/><arg type="o" direction="out"/></method></interface></node>'
        interface=Gio.DBusNodeInfo.new_for_xml(xml).interfaces[0]
        for code in (0,1,2):
            def called(conn,sender,path,interface,method,params,invocation):
                options=params.unpack()[0]
                handle='/org/freedesktop/portal/desktop/request/'+sender[1:].replace('.','_')+'/'+options['handle_token']
                invocation.return_value(GLib.Variant('(o)',(handle,)))
                conn.emit_signal(sender,handle,'org.freedesktop.portal.Request','Response',GLib.Variant('(ua{sv})',(code,{'session_handle':GLib.Variant('o','/session/test')})))
            registration=self.bus.register_object(module.PATH,interface,called,None,None)
            portal=module.Portal.__new__(module.Portal);portal.bus=self.bus;portal.cancel=threading.Event()
            try:
                if code==0:self.assertEqual(portal.request(module.RD,'CreateSession','(a{sv})',[{}])['session_handle'],'/session/test')
                else:
                    with self.assertRaisesRegex(RuntimeError,'denied or cancelled'):portal.request(module.RD,'CreateSession','(a{sv})',[{}])
            finally:self.bus.unregister_object(registration)
    def test_pause_racing_resume_aborts_consent(self):
        portal=module.Portal.__new__(module.Portal);portal.bus=self.bus;portal.cancel=threading.Event()
        portal.closed_subscription=portal.pipeline=portal.fd=portal.session=portal.frame_id=None
        with self.assertRaisesRegex(RuntimeError,'Paused locally'):portal.start(lambda:False)
        xml='<node><interface name="org.freedesktop.portal.RemoteDesktop"><method name="CreateSession"><arg type="a{sv}" direction="in"/><arg type="o" direction="out"/></method></interface><interface name="org.freedesktop.portal.Request"><method name="Close"/></interface></node>'
        info=Gio.DBusNodeInfo.new_for_xml(xml)
        def called(conn,sender,path,interface,method,params,invocation):
            if method=='Close':invocation.return_value(None);return
            options=params.unpack()[0]
            invocation.return_value(GLib.Variant('(o)',('/org/freedesktop/portal/desktop/request/'+sender[1:].replace('.','_')+'/'+options['handle_token'],)))
        registrations=[self.bus.register_object(module.PATH,info.interfaces[0],called,None,None)]
        wanted=[True];portal.wanted=lambda:wanted[0]
        threading.Timer(.3,lambda:wanted.__setitem__(0,False)).start()
        try:
            with self.assertRaisesRegex(RuntimeError,'cancelled or timed out'):portal.request(module.RD,'CreateSession','(a{sv})',[{}])
        finally:
            for r in registrations:self.bus.unregister_object(r)

if __name__=='__main__':unittest.main()
