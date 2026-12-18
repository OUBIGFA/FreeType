"""Date preferences and the complete symbol lookup through a private real service."""
import json
import os
import time
import unittest
from test_update_handoff import ServerFixture

@unittest.skipUnless(os.name == 'nt', 'Windows service')
class DateSymbolTests(ServerFixture, unittest.TestCase):
    copy_server = False

    def test_candidate_choices_and_numbered_email_survive_restart(self):
        with self.lexicon.open('a', encoding='utf-8') as file:
            file.write('shi jian\t时间\t9000\nri qi\t日期\t9000\nxing qi\t星期\t9000\nri qi shi jian\t日期时间\t9000\n')
        process, connection = self.ready()
        config = self.call(connection, 'get_config')['config']
        rows = self.call(connection, 'get_candidate_options', )['candidate_options']
        self.assertEqual(len(rows), 28)
        combined = [row for row in rows if row['id'].startswith('datetime:')]
        self.assertEqual(len(combined), 4)
        self.assertTrue(all(row['group'] == '日期和时间' for row in combined))
        hidden = [row['id'] for row in rows]
        config.update(date_time=True, hidden_candidate_options=hidden)
        self.call(connection, 'set_config', config=config)
        for code, word in [('rq', '日期'), ('shijian', '时间'), ('rqsj', '日期时间')]:
            frame = self.type(connection, code)
            self.assertIn(word, frame['candidates'])
            self.assertFalse(set(row['text'] for row in rows) & set(frame['candidates']))
        frame = self.type(connection, 'aifreeorg@')
        self.assertEqual(frame['candidates'][:3], ['@qq.com', '@163.com', '@gmail.com'])
        self.assertEqual(frame['labels'][:3], ['1','2','3'])
        for preview in (True,False):
            frame = self.call(connection, 'key', key={'keysym':ord('2'),'modifiers':0,'test':preview})['frame']
        self.assertEqual(frame['commit'], 'aifreeorg@163.com')
        self.call(connection, 'shutdown')
        process.wait(timeout=20)
        _, connection = self.ready()
        self.assertEqual(self.call(connection,'get_config')['config']['hidden_candidate_options'],hidden)
        self.assertEqual(self.type(connection,'shijian')['candidates'][0],'时间')
        candidates = self.type(connection, 'rqsj')['candidates']
        self.assertEqual(candidates[0], '日期时间')
        self.assertFalse(any(':' in text for text in candidates))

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
