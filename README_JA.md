# SUB6

SUB6 は [Sub2API](https://github.com/Wei-Shaw/sub2api) を基に独立して保守する配布版で、[Ranxi フォーク](https://github.com/ranxi2001/sub2api) の変更も含みます。[SUB6 0.1.24](https://github.com/zhang2580384/SUB6/releases/tag/v0.1.24) は Wei-Shaw v0.2.28 と v0.2.29 の変更を選択的に取り込みました。移行 347 は手動での確認が必要です。[審査記録](maintenance/2026-12-12-weishaw-v028-v029-review.md)を参照してください。

[ビルド手順・中文](README.md) · [移行と互換性](maintenance/UPGRADE-v0.1.24.md) · [配備](deploy/README.md)

Go 1.27.5、Node.js 22 以降、pnpm 9.15.9、PostgreSQL、Redis が必要です。依存関係は `--frozen-lockfile --ignore-scripts` で導入し、フロントエンドの後に `-tags embed` でバックエンドをビルドしてください。正式版は完全なソース、フロントエンド内蔵 Linux amd64 バイナリ、実行資源と Docker イメージアーカイブを提供します（レジストリへの公開はありません）。[ビルドと実行条件](maintenance/BUILD-v0.1.18.md) を参照してください。既存の自動インストーラーは無効化しており、更新は SUB6 リポジトリの検証済み資産のみを受け付けます。

Grok の少量トークン監視修正と、累計入金・管理者加算・手動上限に対応した独立 IP 許可リストを保持します。撤回済みの独自画像オーケストレーションは含めません。本番環境は自動更新しません。起動時のデータベース移行前にバックアップと復元手順を確認してください。

QQ コミュニティ：**1126616545**。

![SUB6 QQ](assets/community/sub6-qq-1126616545.png)

元の LGPL-3.0、著作権表示、上流への帰属を保持します。組み込まれた BEpusdt は GPL-3.0 です。結合されたサーバーの配布には対応ソース提供などの GPL 条件も適用されます。[第三者ライセンス](THIRD_PARTY_NOTICES.md) を参照してください。

Optional operator-installed rolling updater: [deploy/managed-updater](deploy/managed-updater/README.md). It coordinates both main and WS gateway containers; migration changes require operator review.

This version includes the stable 0.1.5 WebSocket isolation fix. See [stable/candidate synchronization](maintenance/2026-11-14-stable-candidate-sync.md).
