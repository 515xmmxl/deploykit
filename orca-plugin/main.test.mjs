import test from 'node:test'
import assert from 'node:assert/strict'

import {
  buildArgs,
  envSuffix,
  matchTargets,
  parseTargets,
  resolveRunTargets
} from './main.mjs'

test('面板传入的目标优先，命令入口未传时回退插件设置', () => {
  assert.deepEqual(resolveRunTargets('test', 'prod'), ['test'])
  assert.deepEqual(resolveRunTargets('test, prod', 'prod'), ['test', 'prod'])
  // 面板明确清空输入（空串）表示部署全部主机，不再回退设置
  assert.deepEqual(resolveRunTargets('', 'prod'), [])
  assert.deepEqual(resolveRunTargets(undefined, 'prod'), ['prod'])
  assert.deepEqual(resolveRunTargets(null, 'prod'), ['prod'])
})

test('parseTargets 去重并忽略空项', () => {
  assert.deepEqual(parseTargets(' a\nb, a, \n'), ['a', 'b'])
  assert.deepEqual(parseTargets(undefined), [])
})

test('未选目标时 buildArgs 加 --all，plan 走 up --dry-run', () => {
  assert.deepEqual(buildArgs('up', [], {}), ['up', '--all'])
  assert.deepEqual(buildArgs('rollback', ['test'], {}), ['rollback', 'test'])
  assert.deepEqual(buildArgs('plan', [], {}), ['up', '--all', '--dry-run', '--skip-build'])
  assert.deepEqual(
    buildArgs('up', ['test'], { skipBuild: true, skipUpload: true, autoRollback: true }),
    ['up', 'test', '--skip-build', '--skip-upload', '--auto-rollback']
  )
})

test('matchTargets 与 deploykit 的 name/ip/tags 匹配一致', () => {
  const hosts = [
    { name: 'test-1', ip: '10.0.0.11', tags: ['test'] },
    { name: 'prod-1', ip: '10.0.0.12', tags: ['prod'] }
  ]
  assert.equal(matchTargets(hosts, []).length, 2)
  assert.deepEqual(matchTargets(hosts, ['test']).map((h) => h.name), ['test-1'])
  assert.deepEqual(matchTargets(hosts, ['10.0.0.12']).map((h) => h.name), ['prod-1'])
})

test('envSuffix 与 deploykit 环境变量后缀规则一致', () => {
  assert.equal(envSuffix('test-1'), 'TEST_1')
  assert.equal(envSuffix('Prod.A'), 'PROD_A')
})
