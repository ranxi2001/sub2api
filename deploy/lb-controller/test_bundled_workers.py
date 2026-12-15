import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import bootstrap
import ingress
import node
from controller import Controller


class BundleTests(unittest.TestCase):
    def test_verified_archive_requires_every_worker_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            archive=root/'archive.tar.gz'
            def build(names):
                with tarfile.open(archive,'w:gz') as tar:
                    for name in names:
                        item=tarfile.TarInfo('deploy/lb-controller/'+name)
                        item.size=3
                        tar.addfile(item,io.BytesIO(b'key'))
                return {'version':'1.2.3','commit':'a'*40,'assets':{'amd64':{'sha256':node.digest(archive)}}}
            with self.assertRaisesRegex(RuntimeError,'release_has_no_worker_bundle'):
                bootstrap.install_bundle(root,build(['node.py']),'amd64',archive)
            release=build(bootstrap.FILES)
            dest=bootstrap.install_bundle(root,release,'amd64',archive)
            self.assertEqual(json.loads((dest/'bundle.json').read_text())['commit'],release['commit'])
            self.assertFalse((root/'node-current').exists())

    def test_node_request_requires_local_inventory_and_canonical_job(self):
        inventory={'id':'node'}
        import sys
        for supplied, args in [({'id':'another'},{}),(inventory,{'task_id':'../outside'})]:
            message={'node':supplied,'action':'cleanup','args':args}
            with patch.object(sys,'stdin') as stdin:
                stdin.buffer=io.BytesIO(json.dumps(message).encode())
                with self.assertRaises((RuntimeError,ValueError)):
                    bootstrap.read_spec(inventory)


class ManagedIngressTests(unittest.TestCase):
    def setUp(self):
        temp=tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root=Path(temp.name)
        self.conf=self.root/'nginx.conf'
        self.original='upstream demo_pool {\n server 127.0.0.1:8001 weight=4;\n server 127.0.0.2:8001 weight=1;\n keepalive 32;\n}'
        self.prefix='# Existing HTTPS config\n'
        self.suffix='\nserver { listen 443; }\n'
        self.conf.write_text(self.prefix+self.original+self.suffix)
        self.ids={'a':'a'*32,'b':'b'*32}
        for name,value in [('CONF',self.root),('safe_file',lambda p:None),('loaded',lambda *args:True),('reload_pool',lambda:None)]:
            ctx=patch.object(ingress,name,value);ctx.start();self.addCleanup(ctx.stop)
        ctx=patch.object(ingress,'probe',side_effect=lambda addr,endpoint:(True,self.ids['a' if addr.startswith('127.0.0.1') else 'b']))
        self.probe=ctx.start();self.addCleanup(ctx.stop)
        self.plan=ingress.prepare('demo',self.root,self.ids)

    def test_withdraw_restore_preserves_weights_and_other_config(self):
        fingerprint=self.plan['fingerprint']
        result=ingress.switch(self.root,'a',True,self.ids,fingerprint)
        self.assertEqual(result['excluded'],['a'])
        self.assertIn('weight=4 down;',self.conf.read_text())
        self.assertEqual(ingress.switch(self.root,'a',False,self.ids,fingerprint)['excluded'],[])
        self.assertEqual(self.conf.read_text(),self.prefix+self.original+self.suffix)

    def test_single_origin_temporarily_adds_verified_standby(self):
        single=self.original.replace(' server 127.0.0.2:8001 weight=1;\n','')
        self.conf.write_text(self.prefix+single+self.suffix)
        plan=ingress.prepare('demo',self.root,self.ids,standbys={'b':'127.0.0.2:8001'})
        self.assertNotIn('backup;',self.conf.read_text())
        ingress.switch(self.root,'a',True,self.ids,plan['fingerprint'])
        self.assertIn('127.0.0.2:8001 backup;',self.conf.read_text())
        ingress.switch(self.root,'a',False,self.ids,plan['fingerprint'])
        self.assertEqual(self.conf.read_text(),self.prefix+single+self.suffix)

    def test_dead_peer_and_operator_edit_block_changes(self):
        self.probe.side_effect=lambda *args:(False,'')
        with self.assertRaisesRegex(RuntimeError,'no_ready_replacement'):
            ingress.switch(self.root,'a',True,self.ids,self.plan['fingerprint'])
        self.conf.write_text(self.conf.read_text()+'# change')
        with self.assertRaisesRegex(RuntimeError,'configuration_changed'):
            ingress.switch(self.root,'a',True,self.ids,self.plan['fingerprint'])

    def test_reload_failure_restores_file_and_does_not_confirm_switch(self):
        with patch.object(ingress,'reload_pool',side_effect=[OSError(),None]):
            with self.assertRaisesRegex(RuntimeError,'ingress_reload_failed'):
                ingress.switch(self.root,'a',True,self.ids,self.plan['fingerprint'])
        self.assertEqual(self.conf.read_text(),self.prefix+self.original+self.suffix)
        self.assertEqual(ingress.status(self.root)['excluded'],[])


class SetupTests(unittest.TestCase):
    def test_incomplete_ingress_check_never_enables_rolling(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg={'site_id':'demo','nodes':[{'id':'a','role':'full'},{'id':'b','role':'gateway'}]}
            c=Controller(cfg,Path(tmp))
            self.addCleanup(c.db.close)
            task={'id':'id','kind':'check_ingress','node_ids':['a','b'],'steps':[]}
            c.instances=lambda:{'a':'a'*32,'b':'b'*32}
            c.cancelled=lambda t:False
            c.mutate=lambda t,n,action,args: {'configured':n=='a','members':['a','b'],'fingerprint':'x'}
            with self.assertRaisesRegex(RuntimeError,'pool_not_identified'):
                c.setup_task(task)
            self.assertFalse(c.routing_plan())
            self.assertFalse(c.routing_available())


class SchemaPlanTests(unittest.TestCase):
    def test_preview_must_match_on_every_node_before_apply(self):
        with tempfile.TemporaryDirectory() as tmp:
            c=Controller({'site_id':'demo','nodes':[{'id':'p','role':'full'},{'id':'g','role':'gateway'}]},Path(tmp))
            self.addCleanup(c.db.close)
            c.cfg['migration_write_enabled'] = True
            task={'id':'t','kind':'schema_apply','preview_id':'old','version':'3.0.0',
                  'apply_migrations':True,'steps':[]}
            c.db.execute('INSERT INTO tasks VALUES(?,?,?)',(task['id'],'fixture',json.dumps(task)))
            c.db.commit()
            sample={'fingerprint':'abc','database':'db','commit':'f'*40,'pending':['sample.sql']}
            c.remote=lambda n,*args: dict(sample,fingerprint=n)
            with self.assertRaisesRegex(RuntimeError,'nodes_do_not_share_schema'):
                c.schema_task(task)
            c.remote=lambda *args: dict(sample)
            c.task=lambda *_:{'kind':'schema_preview','state':'complete','node_ids':['p','g'],
                              'version':'3.0.0','schema_plan':dict(sample,pending=[])}
            with self.assertRaisesRegex(RuntimeError,'schema_preview_changed'):
                c.schema_task(task)
