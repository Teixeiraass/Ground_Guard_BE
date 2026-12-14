INSERT INTO faqs (question, answer, category, order_number) VALUES
(
  'Qual a diferença entre a controladora e o sensor?',
  $$A controladora é o aparelho que fica ligado na tomada, conectado ao Wi-Fi, e aciona a irrigação. Os sensores ficam espetados no solo, medem a umidade e enviam a leitura para a controladora. Uma controladora atende vários sensores.$$,
  'FIRST_STEPS',
  1
),
(
  'Por que meu sensor aparece offline?',
  $$O sensor fica offline quando a controladora deixa de receber as leituras dele. Confira se a controladora está ligada e online, se o sensor está dentro do alcance e se a bateria ou alimentação do sensor está ok. Assim que uma leitura nova chegar, ele volta a aparecer online.$$,
  'IOT',
  2
),
(
  'Como funciona a irrigação automática?',
  $$Em Preferências de Irrigação você define a umidade mínima de cada zona. Quando a leitura do sensor fica abaixo desse limite, a controladora liga a irrigação daquela zona. Você também pode criar agendamentos fixos na aba Agenda ou ligar e desligar manualmente pelo app.$$,
  'IRRIGATION',
  3
),
(
  'O que significa a Saúde do Solo?',
  $$É quanto tempo, nas últimas 24 horas, cada sensor passou com a umidade dentro da faixa ideal. Quanto maior, melhor. Sensores offline não entram na conta. O detalhe de cada sensor fica no seu Perfil, em Saúde do Solo.$$,
  'TIPS',
  4
),
(
  'Como coloco meus sensores no mapa?',
  $$Na aba Mapa, toque em "Posicionar sensores", escolha o sensor e toque no ponto do mapa onde ele está. Se estiver do lado do sensor, use "Usar minha localização" para gravar a posição exata.$$,
  'TIPS',
  5
),
(
  'Como atualizo o firmware da controladora?',
  $$Quando sai uma versão nova, o app avisa na tela da controladora. Você pode atualizar na hora ou ativar a atualização automática. Durante a atualização a controladora reinicia sozinha; se algo der errado, ela volta para a versão anterior.$$,
  'IOT',
  6
),
(
  'Como removo uma controladora da minha conta?',
  $$Em Dispositivos, toque nos três pontinhos da controladora e escolha "Remover da conta". O aparelho continua funcionando e pode ser cadastrado de novo depois, inclusive em outra conta.$$,
  'ACCOUNT',
  7
);

INSERT INTO tutorials (title, description, content, category, order_number) VALUES
(
  'Instalando sua controladora',
  'Do unboxing ao primeiro sinal online.',
  $$1. Ligue a controladora na tomada, perto de onde fica a válvula de irrigação.
2. No app, toque em "Adicionar controladora" e deixe o Bluetooth do celular ligado.
3. Escolha a controladora na lista e informe a rede Wi-Fi e a senha.
4. Aguarde a confirmação: a controladora aparece como online em Dispositivos.

Dica: a controladora só funciona em redes Wi-Fi de 2,4 GHz.$$,
  'FIRST_STEPS',
  1
),
(
  'Adicionando um sensor de solo',
  'Leia o QR code e dê um nome para a zona.',
  $$1. Selecione a controladora que vai receber o sensor.
2. Toque em "Adicionar sensor" e aponte a câmera para o QR code do sensor. Se o código estiver apagado, digite-o manualmente.
3. Dê um nome que identifique a zona, por exemplo "Horta" ou "Canteiro da frente".
4. Espete o sensor no solo, na altura das raízes, longe de pedras e da saída de água.

Em poucos minutos a primeira leitura de umidade aparece no app.$$,
  'FIRST_STEPS',
  2
),
(
  'Configurando a irrigação automática',
  'Deixe o Ground Guard regar na hora certa.',
  $$1. Abra Perfil > Preferências de Irrigação e escolha o sensor.
2. Defina a umidade mínima: abaixo dela, a irrigação liga sozinha.
3. Ajuste a duração de cada irrigação e o máximo de irrigações por dia.
4. Se preferir horários fixos, crie agendamentos na aba Agenda.

Acompanhe o resultado em Saúde do Solo: o ideal é ficar mais de 85% do tempo na faixa ideal.$$,
  'IRRIGATION',
  3
);
