"""Date preferences and the complete symbol lookup through a private real service."""
import json
import os
import time
import unittest
from test_update_handoff import ServerFixture

@unittest.skipUnless(os.name == 'nt', 'Windows service')
class DateSymbolTests(ServerFixture, unittest.TestCase):
    copy_server = False

    def ready(self):
        process = self.launch(self.server)
        connection = self.connect()
        deadline = time.monotonic() + 30
        while not self.call(connection, 'hello', session=True, app='date-symbol-test.exe')['status']['ready']:
            self.assertLess(time.monotonic(), deadline)
            time.sleep(0.02)
        return process, connection

    def type(self, connection, code):
        self.call(connection, 'reset', commit=False)
        for char in code:
            for preview in (True, False):
                result = self.call(connection, 'key', key={'keysym':ord(char),'modifiers':0,'test':preview})
        return result['frame']

    def test_custom_dates_symbols_and_preference_restart(self):
        with self.lexicon.open('a', encoding='utf-8') as file:
            file.write('ri qi\t日期\t9000\nda yu\t大于\t9000\nbu deng yu\t不等于\t9000\nda yu deng yu\t大于等于\t9000\n')
        process, connection = self.ready()
        config = self.call(connection, 'get_config')['config']
        formats = ['%d/%m/%Y', '%Y-%m-%d']
        config.update(date_time=True, date_formats=formats, symbol_suggest=True, emoji_suggest=True, page_size=9)
        self.call(connection, 'set_config', config=config)
        previews = self.call(connection,'preview_date_formats',formats=formats)['date_format_preview']
        frame = self.type(connection,'rq')
        self.assertEqual(frame['candidates'][1],previews[0])
        chosen = frame['candidates'].index(previews[1])
        self.call(connection,'select',index=chosen)
        frame = self.type(connection,'rq')
        self.assertEqual(frame['candidates'][1],previews[1])
        for code,expected in [("bu'deng'yu",'≠'),('budengyu','≠'),('dayudengyu','≥'),('dayu','>'),('dayufuhao','>'),('dayudengyufuhao','≥'),('pingfangmi','m²'),('jifen','∫'),('alpha','α')]:
            frame = self.type(connection,code)
            self.assertIn(expected,frame['candidates'],code)
            self.assertNotIn('等于🟰',frame['candidates'],code)
            response = self.call(connection,'select',index=frame['candidates'].index(expected))
            self.assertEqual(response['frame']['commit'],expected)
        self.call(connection,'reset',commit=False)
        self.call(connection,'shutdown')
        process.wait(timeout=20)
        _, connection = self.ready()
        frame = self.type(connection,'rq')
        self.assertEqual(frame['candidates'][1],previews[1], '重启后应保留格式偏好')
        self.assertEqual(self.call(connection,'get_config')['config']['date_formats'],formats)
